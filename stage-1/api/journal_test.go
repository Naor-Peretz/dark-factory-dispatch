package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJournalSurvivesTornTail(t *testing.T) {
	dir := t.TempDir()
	j, recs, err := OpenJournal(dir)
	if err != nil || len(recs) != 0 {
		t.Fatalf("open: %v %d", err, len(recs))
	}
	var last uint64
	for _, r := range []string{`{"t":"a"}`, `{"t":"b"}`} {
		last = j.Append([]byte(r))
	}
	if err := j.Wait(last); err != nil {
		t.Fatal(err)
	}
	// a record cut off mid-write by SIGKILL
	f, _ := os.OpenFile(filepath.Join(dir, "journal.log"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`0badc0de {"t":"c","fx":[`)
	f.Close()
	_, recs, err = OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || string(recs[1]) != `{"t":"b"}` {
		t.Fatalf("records after torn tail: %q", recs)
	}
	st, _ := os.Stat(filepath.Join(dir, "journal.log"))
	if want := int64(len("00000000 {\"t\":\"a\"}\n") * 2); st.Size() != want {
		t.Fatalf("torn tail not cut: size %d want %d", st.Size(), want)
	}
}
