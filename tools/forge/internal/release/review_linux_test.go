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

//go:build linux

package release

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"
)

func TestSummaryNarrowTTY(t *testing.T) {
	ptmx, pts := openNarrowTTY(t)
	app := nabat.MustNew("forge", nabat.WithIO(nabat.NewIO(pts, pts, io.Discard)))
	c := nabattest.Context(t, app)
	require.Less(t, c.IO().TerminalWidth(), 64)
	showSummary(c, exampleReview())

	deadline := time.Now().Add(2 * time.Second)
	var got []byte
	var buf [256]byte
	for time.Now().Before(deadline) {
		if err := ptmx.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		n, err := ptmx.Read(buf[:])
		got = append(got, buf[:n]...)
		text := string(got)
		if strings.Contains(text, "Module") && strings.Contains(text, "binding") {
			break
		}
		if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
	}
	text := string(got)
	assert.Contains(t, text, "Module")
	assert.Contains(t, text, "binding")
	assert.NotContains(t, text, "| Module |")
}

func openNarrowTTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := ptmx.Close(); closeErr != nil {
			t.Errorf("close ptmx: %v", closeErr)
		}
	})
	fd := int(ptmx.Fd())
	require.NoError(t, unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	require.NoError(t, err)
	pts, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := pts.Close(); closeErr != nil {
			t.Errorf("close pts: %v", closeErr)
		}
	})
	require.NoError(t, unix.IoctlSetWinsize(int(pts.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 40}))
	return ptmx, pts
}
