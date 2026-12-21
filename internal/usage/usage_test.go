package usage

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRecorderFollowUpWindow(t *testing.T) {
	dir := t.TempDir()
	r := NewRecorder(dir)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }

	r.Record("affected", ErrNotFound, 100)
	now = now.Add(FollowWindow + time.Second) // too late to count as a follow-up
	r.Record("affected", OK, 2000)
	r.Record("affected", ErrAmbiguous, 50)
	now = now.Add(time.Minute)
	r.Record("affected", OK, 70000)

	f, err := Load(filepath.Join(dir, FileName))
	if err != nil || f == nil {
		t.Fatalf("load: %v", err)
	}
	a := f.Tools["affected"]
	if a.Calls != 4 || a.Errors() != 2 || a.Outcomes[OK] != 2 {
		t.Fatalf("counts: %+v", a)
	}
	if a.AfterError != (FollowUp{SameTool: 1, SameToolOK: 1}) {
		t.Fatalf("after error: %+v", a.AfterError)
	}
	// Sizes count answers only.
	if a.Sizes["1k-4k"] != 1 || a.Sizes[">=64k"] != 1 || len(a.Sizes) != 2 {
		t.Fatalf("sizes: %v", a.Sizes)
	}
	if f.Since != "2026-12-20" || f.Updated != "2026-12-20" || f.Sessions != 1 || f.Format != Format {
		t.Fatalf("header: %+v", f)
	}
}

// Two MCP servers (two agents) on one data dir add to the same file.
func TestRecordersShareFile(t *testing.T) {
	dir := t.TempDir()
	a, b := NewRecorder(dir), NewRecorder(dir)
	var wg sync.WaitGroup
	for _, r := range []*Recorder{a, b} {
		wg.Add(1)
		go func(r *Recorder) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				r.Record("search_graph", OK, 10)
			}
		}(r)
	}
	wg.Wait()
	f, err := Load(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Tools["search_graph"].Calls; got != 50 || f.Sessions != 2 {
		t.Fatalf("calls %d, sessions %d", got, f.Sessions)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName+".lock")); !os.IsNotExist(err) {
		t.Fatalf("lock left behind: %v", err)
	}
}

func TestRecorderOffAndReset(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvVar, "off")
	if NewRecorder(dir) != nil {
		t.Fatal("recorder with SYNAPSE_USAGE=off")
	}
	t.Setenv(EnvVar, "")
	var nilRec *Recorder
	nilRec.Record("x", OK, 1) // no panic

	// A damaged file is replaced, not a reason to stop counting.
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	NewRecorder(dir).Record("get_symbol", OK, 1)
	f, err := Load(path)
	if err != nil || f.Tools["get_symbol"].Calls != 1 {
		t.Fatalf("after damaged file: %v %+v", err, f)
	}
	if err := Reset(dir); err != nil {
		t.Fatal(err)
	}
	if f, err := Load(path); f != nil || err != nil {
		t.Fatalf("after reset: %+v %v", f, err)
	}
}

func TestSizeBucket(t *testing.T) {
	for chars, want := range map[int]string{0: "<1k", 1023: "<1k", 1024: "1k-4k", 16384: "16k-64k", 1 << 20: ">=64k"} {
		if got := SizeBucket(chars); got != want {
			t.Fatalf("SizeBucket(%d) = %s, want %s", chars, got, want)
		}
	}
}
