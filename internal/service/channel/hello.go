package channel

import (
	"os"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/computername"
)

// defaultLabel names the computer in the hello when nothing else does, in
// the desktop's words.
const defaultLabel = "this computer"

// hostname is os.Hostname and computerName computername.Name; tests
// replace them.
var (
	hostname     = os.Hostname
	computerName = computername.Name
)

// hello describes this computer at the start of a watch stream. In
// server-authoritative mode the server decides, so no standing is sent.
// The variant is the desktop's for its production backend.
func (pv *Provider) hello(c entity.Credential, standing string) *aiserverv1.GrokBotUserComputerHello {
	if c.ServerAuthoritative {
		standing = ""
	}
	setup := true
	generation := int32(5)
	capabilities := &aiserverv1.GrokBotUserComputerCapabilities{AiToolSetup: &setup, MessagesOpGeneration: &generation}
	if pv.DesktopMcp {
		// Always the same, with or without servers: Grok Bot reads it when
		// the stream starts, and servers can be added later. The sandbox of
		// the desktop's host is not announced.
		capabilities.DesktopMcp, capabilities.DesktopMcpConfigFingerprint = &setup, &setup
		capabilities.DesktopMcpBatchedSoftBudget = &setup
	}
	return &aiserverv1.GrokBotUserComputerHello{
		Label:               pv.label(),
		LocalRoot:           pv.LocalRoot,
		TerminalsFolder:     pv.TerminalsFolder,
		Standing:            standing,
		Variant:             "sand",
		ServerAuthoritative: c.ServerAuthoritative,
		Capabilities:        capabilities,
	}
}

// label is the computer's label in the hello: the machine's label, else,
// like the desktop's computerLabel since 1.9, the computer's name
// (computername.Name), else defaultLabel. The machine's label is the
// computer's name unless one was chosen, which the desktop has no way to.
func (pv *Provider) label() string {
	if label := entity.TrimSpace(pv.Machine.Label); label != "" {
		return label
	}
	host, err := hostname()
	if err != nil {
		host = ""
	}
	return computerName(host, defaultLabel)
}

// standing is the standing mode announced in hello; the server decides in
// server-authoritative mode, so none is sent.
func (pv *Provider) standing(c entity.Credential) string {
	if c.ServerAuthoritative || pv.Standing == nil {
		return ""
	}
	return string(pv.Standing())
}
