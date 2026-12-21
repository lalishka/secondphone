package main

import (
	"container/list"
	"sync"
)

const (
	// maxStreamsPerClient is how many GET /mcp event streams one client keeps.
	// A client needs one; a newer one replaces the oldest.
	maxStreamsPerClient = 2
	// maxEventStreams is how many event streams all clients keep together. It
	// leaves most of maxPublicConns for requests, so streams alone can never
	// stop the phone from answering.
	maxEventStreams = 64
)

// streamRegistry tracks open event streams, oldest first, and closes the
// oldest when a client or all clients together go over their limit.
type streamRegistry struct {
	mu    sync.Mutex
	order *list.List // of *openStream
}

type openStream struct {
	client string
	close  func()
}

func newStreamRegistry() *streamRegistry { return &streamRegistry{order: list.New()} }

// add registers a stream and returns the function that removes it again.
// close is called at most once, outside the lock, when the stream is evicted.
func (r *streamRegistry) add(client string, close func()) (remove func()) {
	r.mu.Lock()
	e := r.order.PushBack(&openStream{client: client, close: close})
	var evict []func()
	n := 0
	for x := r.order.Back(); x != nil; {
		prev := x.Prev()
		if x.Value.(*openStream).client == client {
			n++
			if n > maxStreamsPerClient {
				evict = append(evict, x.Value.(*openStream).close)
				r.order.Remove(x)
			}
		}
		x = prev
	}
	for r.order.Len() > maxEventStreams {
		front := r.order.Front()
		evict = append(evict, front.Value.(*openStream).close)
		r.order.Remove(front)
	}
	r.mu.Unlock()
	for _, f := range evict {
		f()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			for x := r.order.Front(); x != nil; x = x.Next() {
				if x == e {
					r.order.Remove(e)
					return
				}
			}
		})
	}
}
