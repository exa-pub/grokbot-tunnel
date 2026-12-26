package admission

import "slices"

const (
	// dedupWindow is how many queue and canceled IDs are remembered.
	dedupWindow = 4096
	// completedWindow is how many completed requests the desktop remembers.
	completedWindow = 1024
)

// dedup remembers the most recent IDs, at most window.
type dedup struct {
	window int
	seen   map[string]bool
	order  []string
}

func newDedup(window int) dedup { return dedup{window: window, seen: map[string]bool{}} }

func (d *dedup) has(id string) bool { return d.seen[id] }

// add reports whether id is new.
func (d *dedup) add(id string) bool {
	if d.seen[id] {
		return false
	}
	d.seen[id] = true
	d.order = append(d.order, id)
	if len(d.order) > d.window {
		delete(d.seen, d.order[0])
		d.order = d.order[1:]
	}
	return true
}

// remove forgets id.
func (d *dedup) remove(id string) {
	if !d.seen[id] {
		return
	}
	delete(d.seen, id)
	d.order = slices.DeleteFunc(d.order, func(seen string) bool { return seen == id })
}
