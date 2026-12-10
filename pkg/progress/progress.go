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

// spinnerFrames are shown one per redraw behind the name of a claimed slot.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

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
	live      []*mpb.Bar
}

// NewRows makes log lines print above the rows created from now on.
func NewRows() *Rows {
	if !interactive {
		return nil
	}
	container := mpb.New(mpb.WithOutput(os.Stderr))
	rows.Store(container)
	return &Rows{container: container}
}

// Wait takes the rows off the screen and sends log lines to stderr again.
func (r *Rows) Wait() {
	if r == nil {
		return
	}
	// Rows go only here, all at once. One taken off earlier is drawn once
	// more in the frame that clears it, next to whatever row took its place,
	// so the screen shows more rows than there are. The last frame prints
	// the lines logged since the previous one.
	for _, row := range r.live {
		row.SetTotal(-1, true)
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

// Slots adds n rows that stay until Wait. A slot shows a spinner and a
// name while a task claims it, and is blank otherwise.
func (r *Rows) Slots(n int) []*Slot {
	slots := make([]*Slot, n)
	if r == nil {
		return slots
	}
	for i := range slots {
		slots[i] = &Slot{}
		r.add(mpb.NopStyle(), mpb.PrependDecorators(slots[i].text()))
	}
	return slots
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
	bar := r.container.New(-1, builder, options...)
	r.live = append(r.live, bar)
	return &Row{bar: bar}
}

// Slot is one row of the rows added by Slots, in a fixed position. A nil
// Slot does nothing.
type Slot struct {
	name atomic.Pointer[string]
}

// text is the decorator of the slot's row.
func (s *Slot) text() decor.Decorator {
	frame := 0
	return decor.Any(func(decor.Statistics) string {
		name := s.name.Load()
		if name == nil {
			return ""
		}
		f := spinnerFrames[frame%len(spinnerFrames)]
		frame++
		return "  " + f + " " + *name
	})
}

// Set makes the slot show name.
func (s *Slot) Set(name string) {
	if s == nil {
		return
	}
	s.name.Store(&name)
}

// Clear leaves the slot blank.
func (s *Slot) Clear() {
	if s == nil {
		return
	}
	s.name.Store(nil)
}

// Row is one live line of the rows, such as a counter. A nil Row does
// nothing.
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
