// Copyright 2026 The Rivaas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"
)

func TestVersionNoteKeepsCommitTextLiteral(t *testing.T) {
	t.Parallel()

	title, body := versionNote("binding", "v0.9.0", []string{
		"binding: fix option_handling and *bold* `code`",
		"binding: explain the change\n\n- keep option_handling\n- cover the empty body",
	}, []string{"config_v0.7.0"})
	assert.Equal(t, "binding (v0.9.0)", title)
	assert.Contains(t, body, "2 unreleased commits:")
	assert.Contains(t, body, "• fix option\\_handling and \\*bold\\* \\`code\\`")
	assert.Contains(t, body, "• explain the change\n  - keep option\\_handling\n  - cover the empty body")
	assert.Contains(t, body, `config\_v0.7.0`)
	assert.Contains(t, body, "internal dependencies")
}

func TestChooseVersionMinorWithoutTerminal(t *testing.T) {
	t.Parallel()

	streams, _, _, errOut := nabattest.NewIO()
	var got string
	app := nabat.MustNew("forge",
		nabat.WithIO(streams),
		nabat.WithCommand("release", nabat.WithRun(func(c *nabat.Context) error {
			version, err := chooseVersion(c, "binding", "rivaas.dev/binding", "v0.9.0", []string{"binding: fix option_handling"}, nil)
			got = version

			return err
		})),
	)
	require.NoError(t, nabattest.Run(t, app, []string{"release"}))
	assert.Equal(t, "v0.10.0", got)
	assert.Contains(t, errOut.String(), "binding  v0.9.0 -> v0.10.0  (minor)")
}

func TestVersionFormKeepsConfirmation(t *testing.T) {
	if os.Getenv("FORGE_VERSION_FORM") == "1" {
		versionFormChild()
		return
	}

	screen, open, err := driveVersionForm(t)
	require.NoError(t, err)
	assert.Contains(t, screen, "binding  v0.9.0 -> v0.10.0  (minor)")
	assert.Contains(t, screen, "config   v0.6.0 -> v0.7.0  (minor)")
	assert.NotContains(t, screen, "Select next version:")
	assert.NotContains(t, screen, "unreleased commits")
	assert.NotContains(t, screen, "option_handling")
	assert.Equal(t, 1, blankRowsBetween(open, "v0.9.0 -> v0.10.0", "config (v0.6.0)"), open)
	assert.Equal(t, 0, blankRowsBetween(screen, "v0.9.0 -> v0.10.0", "v0.6.0 -> v0.7.0"), screen)
}

func blankRowsBetween(screen, before, after string) int {
	lines := strings.Split(screen, "\n")
	start, end := -1, -1
	for i, line := range lines {
		if start < 0 && strings.Contains(line, before) {
			start = i
			continue
		}
		if start >= 0 && strings.Contains(line, after) {
			end = i
			break
		}
	}
	if start < 0 || end < 0 {
		return -1
	}
	for _, line := range lines[start+1 : end] {
		if strings.TrimSpace(line) != "" {
			return -1
		}
	}

	return end - start - 1
}

func versionFormChild() {
	streams := nabat.NewIO(os.Stdin, os.Stdout, os.Stderr)
	app, err := nabat.New("forge",
		nabat.WithIO(streams),
		nabat.WithRun(func(c *nabat.Context) error {
			modules := []struct {
				dir, path, latest, subject string
			}{
				{"binding", "rivaas.dev/binding", "v0.9.0", "binding: fix option_handling"},
				{"config", "rivaas.dev/config", "v0.6.0", "config: bump go"},
			}
			for _, mod := range modules {
				if _, chooseErr := chooseVersion(c, mod.dir, mod.path, mod.latest, []string{mod.subject}, nil); chooseErr != nil {
					fmt.Fprintf(os.Stderr, "ERR %v\n", chooseErr)

					return chooseErr
				}
			}
			fmt.Fprintln(os.Stderr, "END")

			return nil
		}),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERR %v\n", err)
		os.Exit(1)
	}
	if err = app.RunArgs(context.Background()); err != nil {
		os.Exit(1)
	}
}

func driveVersionForm(t *testing.T) (string, string, error) {
	t.Helper()
	const (
		rows uint16 = 40
		cols uint16 = 100
	)
	master, slave, err := openFormPTY(rows, cols)
	if err != nil {
		return "", "", err
	}
	defer func() {
		if closeErr := master.Close(); closeErr != nil {
			t.Errorf("close pty master: %v", closeErr)
		}
	}()

	cmd := exec.Command(os.Args[0], "-test.run=^TestVersionFormKeepsConfirmation$") //nolint:gosec // G204: re-executes this test
	cmd.Env = formEnv()
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		if closeErr := slave.Close(); closeErr != nil {
			return "", "", closeErr
		}

		return "", "", err
	}
	if err = slave.Close(); err != nil {
		stopFormChild(cmd)

		return "", "", err
	}

	screen := newFormScreen(int(cols), int(rows))
	reads := make(chan []byte, 32)
	go func() {
		var buf [4096]byte
		for {
			n, readErr := master.Read(buf[:])
			if n > 0 {
				reads <- append([]byte(nil), buf[:n]...)
			}
			if readErr != nil {
				close(reads)
				return
			}
		}
	}()

	sent := 0
	var open string
	keys := []string{"\r", "\r"}
	confirmed := []string{
		"binding  v0.9.0 -> v0.10.0",
		"config   v0.6.0 -> v0.7.0",
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	idle := time.NewTimer(200 * time.Millisecond)
	defer idle.Stop()
	done := false
	for !done {
		select {
		case chunk, ok := <-reads:
			if !ok {
				done = true
				break
			}
			replyForm(master, chunk, screen)
			screen.write(chunk)
			if strings.Contains(screen.text(), "END") || strings.Contains(screen.text(), "ERR") {
				done = true
			}
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(200 * time.Millisecond)
		case <-idle.C:
			vis := screen.visible()
			ready := strings.Contains(vis, "Select next version:") && strings.Contains(vis, "Custom")
			previousDone := sent == 0 || strings.Contains(screen.text(), confirmed[sent-1])
			if sent < len(keys) && ready && previousDone {
				if sent == 1 {
					open = vis
				}
				if _, writeErr := master.Write([]byte(keys[sent])); writeErr != nil {
					stopFormChild(cmd)

					return screen.text(), open, writeErr
				}
				sent++
			}
			idle.Reset(200 * time.Millisecond)
		case <-deadline.C:
			stopFormChild(cmd)

			return screen.text(), open, fmt.Errorf("timeout after %d keys\n%s", sent, screen.text())
		}
	}
	stopFormChild(cmd)
	if sent != len(keys) {
		return screen.text(), open, fmt.Errorf("sent %d keys\n%s", sent, screen.text())
	}
	if strings.Contains(screen.text(), "ERR") {
		return screen.text(), open, fmt.Errorf("child failed\n%s", screen.text())
	}

	return screen.text(), open, nil
}

func formEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TERM=") || strings.HasPrefix(kv, "FORGE_VERSION_FORM=") {
			continue
		}
		out = append(out, kv)
	}

	return append(out, "FORGE_VERSION_FORM=1", "TERM=xterm-256color")
}

func openFormPTY(rows, cols uint16) (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, closePTY(master, err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		return nil, nil, closePTY(master, err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, closePTY(master, err)
	}
	ws := &unix.Winsize{Row: rows, Col: cols}
	if err = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		if closeErr := closePTY(slave, err); closeErr != nil {
			err = closeErr
		}

		return nil, nil, closePTY(master, err)
	}

	return master, slave, nil
}

func replyForm(master *os.File, chunk []byte, scr *formScreen) {
	s := string(chunk)
	row, col := scr.cursor()
	if strings.Contains(s, "\x1b[6n") {
		if _, err := fmt.Fprintf(master, "\x1b[%d;%dR", row, col); err != nil {
			return
		}
	}
	replies := []struct {
		needle string
		answer string
	}{
		{"\x1b]11;?", "\x1b]11;rgb:282a/282a/282a\x07"},
		{"\x1b[c", "\x1b[?6c"},
		{"\x1b[?2026$p", "\x1b[?2026;2$y"},
		{"\x1b[?2027$p", "\x1b[?2027;2$y"},
	}
	for _, item := range replies {
		if !strings.Contains(s, item.needle) {
			continue
		}
		if _, err := master.Write([]byte(item.answer)); err != nil {
			return
		}
	}
}

func closePTY(f *os.File, err error) error {
	closeErr := f.Close()
	if closeErr == nil {
		return err
	}

	return errors.Join(err, closeErr)
}

func stopFormChild(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	err := cmd.Process.Kill()
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return
	}
	err = cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return
	}
}

type formScreen struct {
	cols, rows int
	cells      [][]rune
	history    []string
	pending    []byte
	x, y       int
}

func newFormScreen(cols, rows int) *formScreen {
	cells := make([][]rune, 0, rows)
	for range rows {
		cells = append(cells, blankFormLine(cols))
	}

	return &formScreen{cols: cols, rows: rows, cells: cells}
}

func blankFormLine(cols int) []rune {
	line := make([]rune, 0, cols)
	for range cols {
		line = append(line, 0)
	}

	return line
}

func (s *formScreen) cursor() (int, int) { return s.y + 1, s.x + 1 }

func (s *formScreen) visible() string {
	var b strings.Builder
	for _, row := range s.cells {
		b.WriteString(strings.TrimRight(string(row), "\x00 "))
		b.WriteByte('\n')
	}

	return b.String()
}

func (s *formScreen) text() string {
	var b strings.Builder
	for _, line := range s.history {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(s.visible())

	return b.String()
}

func (s *formScreen) write(p []byte) {
	if len(s.pending) > 0 {
		p = append(append([]byte{}, s.pending...), p...)
		s.pending = nil
	}
	for len(p) > 0 {
		if p[0] == 0x1b {
			next := s.escape(p)
			if next == nil {
				s.pending = append([]byte{}, p...)
				return
			}
			p = next
			continue
		}
		switch p[0] {
		case '\n':
			s.y++
			s.x = 0
			s.scroll()
		case '\r':
			s.x = 0
		case '\b':
			if s.x > 0 {
				s.x--
			}
		default:
			r, size := utf8.DecodeRune(p)
			if r == utf8.RuneError && size == 1 {
				p = p[1:]
				continue
			}
			s.put(r)
			p = p[size:]
			continue
		}
		p = p[1:]
	}
}

func (s *formScreen) put(r rune) {
	if s.x >= s.cols {
		s.y++
		s.x = 0
		s.scroll()
	}
	if s.y >= 0 && s.y < s.rows && s.x >= 0 && s.x < s.cols {
		s.cells[s.y][s.x] = r
	}
	s.x++
}

func (s *formScreen) scroll() {
	for s.y >= s.rows {
		s.history = append(s.history, strings.TrimRight(string(s.cells[0]), "\x00 "))
		copy(s.cells, s.cells[1:])
		s.cells[s.rows-1] = blankFormLine(s.cols)
		s.y--
	}
}

func (s *formScreen) escape(p []byte) []byte {
	if len(p) < 2 {
		return nil
	}
	switch p[1] {
	case '[':
		return s.csi(p)
	case ']':
		return s.osc(p)
	default:
		return p[2:]
	}
}

func (s *formScreen) osc(p []byte) []byte {
	for i := 2; i < len(p); i++ {
		if p[i] == 0x07 {
			return p[i+1:]
		}
		if p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\' {
			return p[i+2:]
		}
	}

	return nil
}

func (s *formScreen) csi(p []byte) []byte {
	i := 2
	for i < len(p) {
		if p[i] >= 0x40 && p[i] <= 0x7e {
			s.applyCSI(string(p[2:i]), p[i])

			return p[i+1:]
		}
		i++
	}

	return nil
}

func (s *formScreen) applyCSI(params string, final byte) {
	if strings.ContainsAny(params, "?>=") {
		return
	}
	parts := strings.Split(params, ";")
	nums := make([]int, 0, len(parts))
	for _, part := range parts {
		n := 0
		ok := part != ""
		for _, r := range part {
			if r < '0' || r > '9' {
				ok = false
				break
			}
			n = n*10 + int(r-'0')
		}
		if ok {
			nums = append(nums, n)
		}
	}
	at := func(i, def int) int {
		if i >= len(nums) || nums[i] == 0 {
			return def
		}

		return nums[i]
	}
	switch final {
	case 'A':
		s.y -= at(0, 1)
		if s.y < 0 {
			s.y = 0
		}
	case 'B':
		s.y += at(0, 1)
		s.scroll()
	case 'C':
		s.x += at(0, 1)
	case 'D':
		s.x -= at(0, 1)
		if s.x < 0 {
			s.x = 0
		}
	case 'H', 'f':
		s.y = at(0, 1) - 1
		s.x = at(1, 1) - 1
	case 'd':
		s.y = at(0, 1) - 1
	case 'G':
		s.x = at(0, 1) - 1
	case 'J':
		mode := 0
		if len(nums) > 0 {
			mode = nums[0]
		}
		if mode == 0 || len(nums) == 0 {
			s.clearFrom(s.x, s.y)
		}
	case 'K':
		if s.y >= 0 && s.y < s.rows {
			for x := max(s.x, 0); x < s.cols; x++ {
				s.cells[s.y][x] = 0
			}
		}
	}
}

func (s *formScreen) clearFrom(x, y int) {
	if y < 0 {
		y = 0
	}
	if y >= s.rows {
		return
	}
	for col := max(x, 0); col < s.cols; col++ {
		s.cells[y][col] = 0
	}
	for row := y + 1; row < s.rows; row++ {
		for col := range s.cells[row] {
			s.cells[row][col] = 0
		}
	}
}
