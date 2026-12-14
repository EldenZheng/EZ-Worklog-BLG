package backend

import "sync"

type FetchProgress struct {
	Done, Total int
	Stage       string
}

// Workers in a later stage can finish while earlier stages are still
// discovering work. Count those completions immediately, but publish them
// only once start supplies the final total for this stage.
type fetchCounter struct {
	mu          sync.Mutex
	done, total int
	stage       string
	changed     []func(FetchProgress)
	// A nonzero end maps the count to a fixed portion of the commit sweep.
	begin, end int
}

func (c *fetchCounter) start(total int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total = total
	c.emitLocked()
}

func (c *fetchCounter) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done++
	c.emitLocked()
}

func (c *fetchCounter) emitLocked() {
	if c.total == 0 {
		return
	}
	p := FetchProgress{Done: c.done, Total: c.total, Stage: c.stage}
	if c.end > 0 {
		p.Done = c.begin + (c.end-c.begin)*c.done/c.total
		p.Total = 100
	}
	for _, f := range c.changed {
		if f != nil {
			f(p)
		}
	}
}
