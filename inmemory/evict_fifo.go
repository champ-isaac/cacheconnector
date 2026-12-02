package inmemory

// fifoEv evicts the key that was stored first. A read or an overwrite does not
// change its place, so it costs no bookkeeping at all.
type fifoEv struct{ q list }

func (f *fifoEv) add(e *entry)              { f.q.pushFront(e) }
func (f *fifoEv) hit(*entry)                {}
func (f *fifoEv) remove(e *entry)           { f.q.remove(e) }
func (f *fifoEv) victim(keep *entry) *entry { return f.q.oldestExcept(keep) }
