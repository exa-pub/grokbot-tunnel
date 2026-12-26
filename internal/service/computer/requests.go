package computer

import (
	"context"
	"errors"
	"log"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/frames"
	"github.com/exa-pub/grokbot-tunnel/internal/service/computer/admission"
	"github.com/exa-pub/grokbot-tunnel/internal/service/computer/replies"
)

func (s *session) accept(f *requestFrame, server bool) {
	if s.pv.Debug {
		if raw, err := protojson.Marshal(f); err == nil {
			log.Printf("request JSON: %s", raw)
		}
	}
	switch verdict, reason := s.admit.Accept(f, server); verdict {
	case admission.Cancel:
		s.cancel(f.RequestId)
	case admission.Reject:
		if err := frames.Reject(f, reason, s.out.Sink); err != nil {
			log.Printf("reject %s: %v", f.RequestId, err)
		}
	case admission.Queued:
		s.alive.Admitted(f.RequestId, s.pv.now())
		s.startJobs()
	case admission.Stop:
		for _, t := range s.admit.StopComputerUse(f.GetStopComputerUse().GetConversationIds()) {
			log.Printf("request %s: computer use stopped", t.ID)
			t.Cancel(frames.ErrComputerUseStopped) // the worker answers the request
		}
	case admission.Ignore:
	}
}

// cancel stops a request and discards its undelivered results. A delivery
// of the request later in the same poll does not start it.
func (s *session) cancel(id string) {
	s.out.Cancel(id)
	switch t := s.admit.Cancel(id); {
	case t == nil:
	case t.Cancel != nil:
		t.Cancel(nil) // the worker reports the cancellation
	default:
		closeCanceled(t.Frame, s.out.Sink)
	}
}

// closeCanceled answers a request canceled before it started.
func closeCanceled(f *requestFrame, sink frames.Sink) {
	if err := frames.CanceledBeforeStart(f, sink); err != nil {
		log.Printf("cancel %s: %v", f.RequestId, err)
	}
}

// startJobs starts backlogged tasks while there are free slots.
func (s *session) startJobs() {
	c := s.cred.Current()
	run, stopped := s.admit.Ready(c.Credential != "", c.ServerAuthoritative)
	for _, t := range stopped {
		if err := frames.Reject(t.Frame, admission.ErrStopped, s.out.Sink); err != nil {
			log.Printf("reject %s: %v", t.ID, err)
		}
	}
	for _, t := range run {
		ctx, cancel := context.WithCancelCause(s.work)
		t.Cancel = cancel
		go func() {
			defer cancel(nil)
			if err := s.pv.Handler.Handle(ctx, t.Frame, t.Server, s.taskSink(ctx)); err != nil {
				log.Printf("request %s: %v", t.ID, err)
			}
			select {
			case s.done <- t.ID:
			case <-s.life.Done():
			}
		}()
	}
}

// startSubmit sends the next batch in the background unless a submit is
// already in flight or backing off. The submit outlives shutdown, which waits
// for it: aborting a batch the server may have accepted would resend it.
func (s *session) startSubmit() {
	credential := s.cred.Current().Credential
	if credential == "" {
		return
	}
	batch := s.out.Next(s.pv.now())
	if batch == nil {
		return
	}
	go func() {
		n, err := s.pv.submitFrames(s.life, dataTimeout, credential, batch)
		s.submitted <- submitted{credential: credential, frames: batch, accepted: n, err: err}
	}()
}

// onSubmitted applies a submit result and keeps draining the replies.
// A failed round never ends the session: like the desktop, it keeps only the
// frames that close their requests, for a limited time.
func (s *session) onSubmitted(r submitted) {
	rejected := connect.CodeOf(r.err) == connect.CodeUnauthenticated
	if r.err != nil {
		s.invalidate(r.credential, r.err)
	}
	if r.err == nil {
		s.alive.Heard(r.frames[:r.accepted], s.pv.now())
	}
	again, failed := s.out.Submitted(s.pv.now(), r.frames, r.accepted, rejected, s.admit.Canceled)
	if failed != nil {
		log.Printf("submit failed %d times: kept %d of %d response frames that close requests, dropped %d "+
			"(%d past their retry budget): %v", replies.SubmitAttempts, failed.Kept, len(r.frames), failed.Dropped, failed.Expired, r.err)
	}
	if again {
		s.startSubmit()
	}
}

// startPoll fetches queued requests in the background and acknowledges the
// previous batch. Shutdown abandons it.
func (s *session) startPoll() {
	c := s.cred.Current()
	if c.Credential == "" || !s.poll.Start(s.pv.now()) {
		return
	}
	req := &aiserverv1.PollGrokBotUserComputerRequestsRequest{
		MachineId:  s.pv.Machine.MachineID,
		Credential: c.Credential,
		AckIds:     s.admit.Acks(),
		Limit:      admission.PollLimit,
	}
	timeout := controlTimeout
	if s.shortPollRanOut {
		timeout = longPollTimeout
	}
	s.shortPollRanOut = false
	ctx, cancel := context.WithTimeout(s.work, timeout)
	s.pollCancel = cancel
	go func() {
		defer cancel()
		r, err := s.pv.Channel.PollGrokBotUserComputerRequests(ctx, connect.NewRequest(req))
		result := polled{credential: c.Credential, server: c.ServerAuthoritative, err: err}
		// The server knows the deadline and may report it first.
		result.ranOut = timeout == controlTimeout && connect.CodeOf(err) == connect.CodeDeadlineExceeded
		if err == nil {
			result.requests = r.Msg.Requests
		}
		s.polled <- result
	}()
}

// abortPoll aborts the poll in flight and asks for another on the next tick,
// without the backoff of a failed poll.
func (s *session) abortPoll() {
	if s.poll.Polling() {
		s.pollCancel()
		s.poll.Trigger()
	}
}

func (s *session) onPolled(r polled) {
	s.shortPollRanOut = r.ranOut
	if r.err != nil {
		s.invalidate(r.credential, r.err)
		if !errors.Is(r.err, context.Canceled) {
			log.Printf("poll: %v", r.err)
		}
		s.poll.Done(s.pv.now(), r.err, false)
		return
	}
	for _, f := range s.admit.Polled(r.requests) {
		s.accept(f, r.server)
	}
	// Poll again right away, like the desktop's poll loop, to deliver the acks
	// and drain the queue.
	s.poll.Done(s.pv.now(), nil, len(s.admit.Acks()) > 0)
	s.startPoll()
}
