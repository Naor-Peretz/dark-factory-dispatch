package api

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Journal is an append-only log with group commit: records are appended in memory in the
// order the state changed, and one goroutine writes and fsyncs them in batches. A caller
// waits for its record to be durable before it answers.
type Journal struct {
	f    *os.File
	path string

	mu       sync.Mutex
	cond     *sync.Cond
	buf      []byte
	appended uint64
	durable  uint64
	failed   error
}

// OpenJournal opens (creating if needed) the journal in dir and returns the intact records
// it holds. A torn record at the end (the process was killed mid-write, so its response was
// never sent) is cut off.
func OpenJournal(dir string) (*Journal, [][]byte, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, "journal.log")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, nil, err
	}
	var recs [][]byte
	r := bufio.NewReaderSize(f, 1<<20)
	var good int64
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			// no trailing newline: a torn record (or EOF)
			break
		}
		rec, ok := decodeLine(line[:len(line)-1])
		if !ok {
			break
		}
		recs = append(recs, rec)
		good += int64(len(line))
	}
	if st, err := f.Stat(); err == nil && st.Size() != good {
		if err := f.Truncate(good); err != nil {
			return nil, nil, err
		}
	}
	if _, err := f.Seek(good, io.SeekStart); err != nil {
		return nil, nil, err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	j := &Journal{f: f, path: path}
	j.cond = sync.NewCond(&j.mu)
	go j.flusher()
	return j, recs, nil
}

func decodeLine(line []byte) ([]byte, bool) {
	if len(line) < 10 || line[8] != ' ' {
		return nil, false
	}
	want, err := strconv.ParseUint(string(line[:8]), 16, 32)
	if err != nil {
		return nil, false
	}
	body := line[9:]
	if crc32.ChecksumIEEE(body) != uint32(want) {
		return nil, false
	}
	return body, true
}

// Append queues a record (compact JSON without newlines) and returns its sequence number.
// Records are written in the order Append is called.
func (j *Journal) Append(rec []byte) uint64 {
	j.mu.Lock()
	j.buf = append(j.buf, fmt.Sprintf("%08x ", crc32.ChecksumIEEE(rec))...)
	j.buf = append(j.buf, rec...)
	j.buf = append(j.buf, '\n')
	j.appended++
	n := j.appended
	j.cond.Broadcast()
	j.mu.Unlock()
	return n
}

// Appended is the sequence number of the last record queued.
func (j *Journal) Appended() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.appended
}

// Wait blocks until record seq is on disk.
func (j *Journal) Wait(seq uint64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for j.durable < seq && j.failed == nil {
		j.cond.Wait()
	}
	if j.durable >= seq {
		return nil
	}
	return j.failed
}

func (j *Journal) flusher() {
	for {
		j.mu.Lock()
		for len(j.buf) == 0 {
			j.cond.Wait()
		}
		batch, target := j.buf, j.appended
		j.buf = nil
		j.mu.Unlock()

		var err error
		if _, err = j.f.Write(batch); err == nil {
			err = j.f.Sync()
		}

		j.mu.Lock()
		if err != nil {
			j.failed = errors.New("journal write failed: " + err.Error())
		} else {
			j.durable = target
		}
		j.cond.Broadcast()
		j.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// compact removes any newline from b (JSON never needs one outside strings, and strings
// escape theirs), so a record is always one line.
func oneLine(b []byte) []byte { return bytes.ReplaceAll(b, []byte{'\n'}, nil) }
