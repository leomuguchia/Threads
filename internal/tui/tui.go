// Package tui keeps an input line pinned under the logs.
package tui

import (
	"bufio"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

type UI struct {
	mu     sync.Mutex
	line   []rune
	old    syscall.Termios
	closed bool
}

func ioctl(fd, req uintptr, p unsafe.Pointer) bool {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p))
	return e == 0
}

// Open returns nil when not on a terminal.
func Open() *UI {
	u := &UI{}
	var out syscall.Termios
	if !ioctl(0, syscall.TCGETS, unsafe.Pointer(&u.old)) || !ioctl(2, syscall.TCGETS, unsafe.Pointer(&out)) {
		return nil
	}
	// no line buffering or echo, ctrl-c still works
	raw := u.old
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if !ioctl(0, syscall.TCSETS, unsafe.Pointer(&raw)) {
		return nil
	}
	u.draw()
	return u
}

func (u *UI) Close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.closed = true
	os.Stderr.WriteString("\r\x1b[K")
	ioctl(0, syscall.TCSETS, unsafe.Pointer(&u.old))
}

func (u *UI) draw() {
	var size struct{ Row, Col, X, Y uint16 }
	ioctl(2, syscall.TIOCGWINSZ, unsafe.Pointer(&size))
	s := u.line
	// show the tail so the input never wraps
	if max := int(size.Col) - 3; max > 0 && len(s) > max {
		s = s[len(s)-max:]
	}
	os.Stderr.WriteString("\r\x1b[K> " + string(s))
}

// Write prints a log above the input line.
func (u *UI) Write(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return os.Stderr.Write(p)
	}
	os.Stderr.WriteString("\r\x1b[K" + strings.TrimSuffix(string(p), "\n") + "\n")
	u.draw()
	return len(p), nil
}

// Listen calls send for every entered line.
func (u *UI) Listen(send func(string)) {
	in := bufio.NewReader(os.Stdin)
	for {
		r, _, err := in.ReadRune()
		if err != nil {
			return
		}
		u.mu.Lock()
		entered, ok := "", false
		switch {
		case r == '\n' || r == '\r':
			entered, ok, u.line = string(u.line), true, nil
		case r == 127 || r == '\b':
			if len(u.line) > 0 {
				u.line = u.line[:len(u.line)-1]
			}
		case r == 21: // ctrl-u
			u.line = nil
		case r == 27: // drop arrow keys
			for in.Buffered() > 0 {
				if b, _ := in.ReadByte(); b >= 'A' && b != '[' {
					break
				}
			}
		case r >= ' ':
			u.line = append(u.line, r)
		}
		if !u.closed {
			u.draw()
		}
		u.mu.Unlock()
		if ok {
			if entered != "" {
				u.Write([]byte("> " + entered + "\n"))
			}
			send(entered)
		}
	}
}
