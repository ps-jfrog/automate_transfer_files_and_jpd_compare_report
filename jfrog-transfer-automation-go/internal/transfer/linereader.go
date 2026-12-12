package transfer

import (
	"bufio"
	"io"
)

// lineReader yields full lines (including the trailing newline) with no
// maximum line length — bufio.Scanner's 64 KB default would truncate the very
// long single-line output some jf versions emit.
type lineReader struct{ r *bufio.Reader }

func newLineReader(r io.Reader) *lineReader { return &lineReader{bufio.NewReaderSize(r, 64*1024)} }

// ReadLine returns the next line; at EOF it returns any partial last line
// together with io.EOF.
func (l *lineReader) ReadLine() (string, error) { return l.r.ReadString('\n') }
