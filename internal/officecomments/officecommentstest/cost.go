package officecommentstest

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/officecomments"
)

// Cheap runs f, which reads or changes a file, and fails the test when it takes longer than any
// file within the limits should, or allocates more than maxBytes. A test that uses it does not run
// beside others, whose memory would count.
//
// Under the race detector it only runs f: that takes 10 to 25 times as long, and sync.Pool, which
// the regexp and JSON packages use, drops memory at random and allocates it again.
func Cheap(t testing.TB, maxBytes uint64, f func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	f()
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	if raceEnabled {
		return
	}
	if took > 30*time.Second {
		t.Fatalf("took %s", took)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > maxBytes {
		t.Fatalf("allocated %d MB, more than %d", used>>20, maxBytes>>20)
	}
}

// Fuzzed lists the threads of pkg, adds one at the anchor, and replies to and resolves the first and
// the last one listed. Whatever pkg holds, that is cheap and never panics, and a file that comes
// back has only the parts Office would read (WellFormed) unless one it did not write was broken
// already.
func Fuzzed(t testing.TB, f officecomments.Format, pkg []byte, at officecomments.Anchor) {
	t.Helper()
	before, listable := WellFormed(pkg), false
	check := func(what string, out []byte, err error) {
		t.Helper()
		if err != nil {
			return
		}
		if err := WellFormed(out); err != nil && (before == nil || err.Error() != before.Error()) {
			t.Fatalf("%s: %v", what, err)
		}
		if _, err := f.List(out); listable && err != nil && !errors.Is(err, officecomments.ErrTooLarge) {
			t.Fatalf("%s: listing the result: %v", what, err)
		}
	}
	Cheap(t, 256<<20, func() {
		threads, err := f.List(pkg)
		listable = err == nil
		c := officecomments.Comment{AuthorID: "agent:p-1", AuthorName: "Claude", CreatedAt: time.Unix(0, 0), Text: "a\nb"}
		out, _, err := f.Add(pkg, at, c)
		check("add", out, err)
		if len(threads) > 1 {
			threads = []officecomments.Thread{threads[0], threads[len(threads)-1]}
		}
		for _, th := range threads {
			out, err := f.Reply(pkg, th.ID, c)
			check("reply", out, err)
			out, err = f.Resolve(pkg, th.ID, !th.Resolved)
			check("resolve", out, err)
		}
	})
}
