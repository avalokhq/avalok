package sources

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
)

// lineSplitter turns a byte stream into lines, keeping the trailing partial line until its
// newline arrives and truncating lines longer than maxLineBytes.
type lineSplitter struct {
	buf      []byte
	skipping bool // dropping the rest of an over-long line
}

func (s *lineSplitter) feed(data []byte, out func(string)) {
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if !s.skipping {
				s.buf = append(s.buf, data...)
				if len(s.buf) > maxLineBytes {
					out(string(s.buf[:maxLineBytes]) + truncMark)
					s.buf = s.buf[:0]
					s.skipping = true
				}
			}
			return
		}
		if !s.skipping {
			s.buf = append(s.buf, data[:i]...)
			out(truncate(string(bytes.TrimSuffix(s.buf, []byte{'\r'}))))
		}
		s.skipping = false
		s.buf = s.buf[:0]
		data = data[i+1:]
	}
}

// flush emits a pending partial line (used when a file is rotated away).
func (s *lineSplitter) flush(out func(string)) {
	if len(s.buf) > 0 && !s.skipping {
		out(truncate(strings.TrimSuffix(string(s.buf), "\r")))
	}
	s.buf = s.buf[:0]
	s.skipping = false
}

// readLine reads one line from br. It returns the text (without the newline, truncated to
// maxLineBytes) and the number of bytes consumed. err is io.EOF only when nothing was read.
func readLine(br *bufio.Reader) (string, int64, error) {
	var (
		sb       []byte
		n        int64
		overflow bool
	)
	for {
		chunk, err := br.ReadSlice('\n')
		n += int64(len(chunk))
		if !overflow {
			sb = append(sb, chunk...)
			if len(sb) > maxLineBytes+1 {
				sb = sb[:maxLineBytes]
				overflow = true
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && (err != io.EOF || n == 0) {
			return "", n, err
		}
		break
	}
	text := strings.TrimSuffix(strings.TrimSuffix(string(sb), "\n"), "\r")
	if overflow {
		text += truncMark
	}
	return text, n, nil
}

// lastLinesRange finds the byte range holding the last n lines of r (size bytes). With
// complete=true a trailing line without newline is excluded (followers pick it up once it is
// finished). At most maxBytes are scanned; if the limit cuts a line, the partial first line is
// skipped.
func lastLinesRange(r io.ReaderAt, size int64, n int, complete bool, maxBytes int64) (start, end int64, err error) {
	if size == 0 || n <= 0 {
		return size, size, nil
	}
	const block = 64 << 10
	buf := make([]byte, block)
	end = size
	var last [1]byte
	if _, err := r.ReadAt(last[:], size-1); err != nil && err != io.EOF {
		return 0, 0, err
	}
	scanTo := size // newlines at positions < scanTo count as line separators
	if last[0] == '\n' {
		scanTo = size - 1
	} else if complete {
		// Exclude the partial last line: find the last newline.
		pos := size
		end = 0
		for pos > 0 && end == 0 {
			sz := int64(block)
			if pos < sz {
				sz = pos
			}
			pos -= sz
			if _, err := r.ReadAt(buf[:sz], pos); err != nil && err != io.EOF {
				return 0, 0, err
			}
			if i := bytes.LastIndexByte(buf[:sz], '\n'); i >= 0 {
				end = pos + int64(i) + 1
			}
			if size-pos > maxBytes {
				break
			}
		}
		if end == 0 {
			return 0, 0, nil
		}
		scanTo = end - 1
	}
	count := 0
	pos := scanTo
	for pos > 0 {
		sz := int64(block)
		if pos < sz {
			sz = pos
		}
		pos -= sz
		if _, err := r.ReadAt(buf[:sz], pos); err != nil && err != io.EOF {
			return 0, 0, err
		}
		for i := sz - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				count++
				if count == n {
					return pos + i + 1, end, nil
				}
			}
		}
		if end-pos > maxBytes {
			// Too much data: start at the first full line inside the budget.
			// The cut point lies inside the block still held in buf.
			cut := end - maxBytes
			if cut < pos {
				cut = pos
			}
			for j := cut - pos; j < sz; j++ {
				if buf[j] == '\n' {
					return pos + j + 1, end, nil
				}
			}
			return end, end, nil
		}
	}
	return 0, end, nil
}

// readLinesRange reads the lines in [start, end).
func readLinesRange(f io.ReaderAt, start, end int64) ([]string, error) {
	if end <= start {
		return nil, nil
	}
	br := bufio.NewReaderSize(io.NewSectionReader(f, start, end-start), 64<<10)
	var out []string
	for {
		line, _, err := readLine(br)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, line)
	}
}

// ctxReader fails reads once ctx is done, so long scans stop promptly.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// isGzip reports whether the file starts with the gzip magic bytes.
func isGzip(f io.ReaderAt, name string) bool {
	var magic [2]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil {
		return false
	}
	_ = name
	return magic[0] == 0x1f && magic[1] == 0x8b
}

// gzipISize reads the ISIZE trailer (uncompressed size mod 2^32). It is exact for the usual
// single-member logrotate files under 4 GiB and only an estimate otherwise.
func gzipISize(f io.ReaderAt, compSize int64) int64 {
	if compSize < 18 {
		return 0
	}
	var b [4]byte
	if _, err := f.ReadAt(b[:], compSize-4); err != nil {
		return 0
	}
	return int64(binary.LittleEndian.Uint32(b[:]))
}

// openContent opens a (possibly gzip) file for sequential line reading.
func openContent(ctx context.Context, f *os.File) (io.Reader, bool, error) {
	if isGzip(f, f.Name()) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, false, err
		}
		gz, err := gzip.NewReader(bufio.NewReaderSize(f, 256<<10))
		if err != nil {
			return nil, true, err
		}
		return ctxReader{ctx, gz}, true, nil
	}
	return ctxReader{ctx, f}, false, nil
}

// countingReader counts bytes read.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

var errBudget = errors.New("budget exhausted")
