// Package linescan reads newline-delimited provider records, such as session
// transcripts and live stream-json output. A single record can carry whole
// attachments (a PDF Read stores its base64 twice), so records are far larger
// than ordinary text lines.
package linescan

import (
	"bufio"
	"io"
)

// MaxRecordBytes bounds the memory one provider record may take. It is a safety
// ceiling, not an expected size.
const MaxRecordBytes = 256 << 20

const (
	readBufferBytes   = 64 << 10
	retainBufferBytes = 1 << 20
)

// Scanner is like bufio.Scanner splitting on lines, except that a line over the
// limit is discarded and counted instead of ending the scan. One unusable record
// must not hide the rest of a transcript, and a live provider pipe must never be
// abandoned.
type Scanner struct {
	r       *bufio.Reader
	max     int
	line    []byte
	skipped int
	err     error
	done    bool
}

// New returns a Scanner limited to MaxRecordBytes per line.
func New(r io.Reader) *Scanner {
	return NewSize(r, MaxRecordBytes)
}

// NewSize returns a Scanner limited to max bytes per line, excluding the newline.
func NewSize(r io.Reader, max int) *Scanner {
	return &Scanner{r: bufio.NewReaderSize(r, readBufferBytes), max: max}
}

// Scan advances to the next line that fits the limit.
func (s *Scanner) Scan() bool {
	for !s.done {
		// Do not hold on to an unusually large record's memory.
		if cap(s.line) > retainBufferBytes {
			s.line = nil
		}
		s.line = s.line[:0]
		oversized := false
		read := 0
		for {
			chunk, err := s.r.ReadSlice('\n')
			read += len(chunk)
			if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
				chunk = chunk[:len(chunk)-1]
			}
			if !oversized {
				if len(s.line)+len(chunk) > s.max {
					oversized = true
					s.line = nil
				} else {
					s.line = append(s.line, chunk...)
				}
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			if err != nil {
				s.done = true
				if err != io.EOF {
					s.err = err
				}
			}
			break
		}
		if oversized {
			s.skipped++
			continue
		}
		if read == 0 {
			return false
		}
		if n := len(s.line); n > 0 && s.line[n-1] == '\r' {
			s.line = s.line[:n-1]
		}
		return true
	}
	return false
}

// Bytes returns the current line. It is only valid until the next Scan.
func (s *Scanner) Bytes() []byte { return s.line }

// Text returns a copy of the current line.
func (s *Scanner) Text() string { return string(s.line) }

// Skipped counts the lines discarded so far for exceeding the limit.
func (s *Scanner) Skipped() int { return s.skipped }

// Err returns the first read error other than io.EOF.
func (s *Scanner) Err() error { return s.err }
