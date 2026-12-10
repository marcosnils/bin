// Package progress draws live progress on stderr: the bars of downloads and
// the rows of the update check. Log lines are printed above rows while they
// are on screen.
package progress

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"sync/atomic"

	"github.com/caarlos0/log"
	"github.com/charmbracelet/x/term"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

// space puts a space between a value and what precedes it on a bar.
var space = decor.WC{C: decor.DextraSpace}

// interactive is false when nothing can be drawn, for example because
// stderr is piped.
var interactive = term.IsTerminal(os.Stderr.Fd())

// rows is the container that log lines are printed above while it is up.
var rows atomic.Pointer[mpb.Progress]

// line holds the start of a log line that the logger has not finished. The
// logger writes a log line in several pieces and ends only the last one with
// a newline. A row drawn between two pieces would land on the same line as
// the unfinished message, and be erased with it at the next redraw, so the
// container is only given finished lines.
var line struct {
	sync.Mutex
	buf bytes.Buffer
}

func init() {
	log.Log = log.New(logWriter{os.Stderr})
}

// logWriter is the destination of the logger. os.Stderr is embedded for its
// file descriptor alone: the logger keeps colours only when it can ask its
// writer for one and check that it is a terminal, and strips them otherwise.
type logWriter struct {
	*os.File
}

func (logWriter) Write(p []byte) (int, error) {
	c := rows.Load()
	if c == nil {
		return os.Stderr.Write(p)
	}
	line.Lock()
	defer line.Unlock()
	line.buf.Write(p)
	// Everything up to the last newline is a finished line; the rest stays.
	b := line.buf.Bytes()
	end := bytes.LastIndexByte(b, '\n') + 1
	if end == 0 {
		return len(p), nil
	}
	_, err := c.Write(line.buf.Next(end))
	return len(p), err
}

// Rows is a set of live lines drawn on stderr, with log lines above them,
// until Wait is called. A nil Rows, which NewRows returns when nothing can
// be drawn, has no rows.
type Rows struct {
	container *mpb.Progress
}

// NewRows makes log lines print above the rows created from now on.
func NewRows() *Rows {
	if !interactive {
		return nil
	}
	container := mpb.New(mpb.WithOutput(os.Stderr))
	rows.Store(container)
	return &Rows{container}
}

// Wait shuts the rows down and sends log lines to stderr again.
func (r *Rows) Wait() {
	if r == nil {
		return
	}
	r.container.Wait()
	line.Lock()
	defer line.Unlock()
	// An unfinished line would stay in the buffer for good once the rows are
	// gone, so it is printed as it is.
	_, _ = os.Stderr.Write(line.buf.Bytes())
	line.buf.Reset()
	rows.Store(nil)
}

// Spinner adds a row that shows name behind a spinner until it is removed.
func (r *Rows) Spinner(name string) *Row {
	return r.add(mpb.NopStyle(), mpb.PrependDecorators(
		decor.Spinner(nil, decor.WC{W: 3}),
		decor.Name(name, space),
	))
}

// Counter adds a row below the others that shows "name done/total", with
// done starting at zero.
func (r *Rows) Counter(name string, total int) *Row {
	// The total is fixed when the row is created, so only the count of
	// finished tasks is taken from the bar, on every frame.
	line := fmt.Sprintf("  %s %%d/%d ", name, total)
	return r.add(mpb.NopStyle(), mpb.BarPriority(math.MaxInt),
		mpb.PrependDecorators(decor.Any(func(s decor.Statistics) string {
			return fmt.Sprintf(line, s.Current)
		})),
	)
}

func (r *Rows) add(builder mpb.BarFillerBuilder, options ...mpb.BarOption) *Row {
	if r == nil {
		return nil
	}
	options = append([]mpb.BarOption{mpb.BarRemoveOnComplete()}, options...)
	return &Row{bar: r.container.New(-1, builder, options...)}
}

// Row is one live line that is taken off the screen when it is removed. A
// nil Row does nothing.
type Row struct {
	bar *mpb.Bar
}

// Increment marks one more task as done on a counter.
func (r *Row) Increment() {
	if r == nil {
		return
	}
	r.bar.IncrInt64(1)
}

// Remove takes the row off the screen. The container prints the lines
// logged so far when it next draws, and it draws once more before Wait
// returns only when a row was removed since its previous frame.
func (r *Row) Remove() {
	if r == nil {
		return
	}
	r.bar.SetTotal(-1, true)
}

// Download copies src into dst under a bar named name for total bytes, or
// for a download of unknown size when total is negative. The bar stays on
// screen once the copy is over.
func Download(dst io.Writer, src io.Reader, name string, total int64) (int64, error) {
	if !interactive {
		return io.Copy(dst, src)
	}
	container := mpb.New(mpb.WithOutput(os.Stderr))
	size := []mpb.BarOption{
		mpb.AppendDecorators(
			decor.CurrentKibiByte("% .1f", space),
			decor.EwmaSpeed(decor.SizeB1024(0), "% .1f", 60, space),
		),
	}
	if total > 0 {
		size = []mpb.BarOption{
			mpb.AppendDecorators(
				decor.CountersKibiByte("% .1f / % .1f", space),
				decor.Percentage(space),
				decor.EwmaSpeed(decor.SizeB1024(0), "% .1f", 60, space),
			),
		}
	}
	bar := container.AddBar(total, append([]mpb.BarOption{mpb.PrependDecorators(decor.Name(name))}, size...)...)
	n, err := io.Copy(dst, bar.JustProxyReader(src))
	// The copy may have failed or the size may be unknown, so the bar is
	// marked complete here: otherwise Wait would wait forever for it.
	bar.SetTotal(-1, true)
	container.Wait()
	return n, err
}
