package acceptance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Lease struct {
	Directory string
	Host      string
	Poll      time.Duration
}

func NewLease(directory string, host string) *Lease {
	return &Lease{Directory: directory, Host: host, Poll: 100 * time.Millisecond}
}

func (l *Lease) Path() string {
	safe := strings.Map(func(character rune) rune {
		switch {
		case character >= 'a' && character <= 'z', character >= '0' && character <= '9', character == '-', character == '.':
			return character
		case character >= 'A' && character <= 'Z':
			return character - 'A' + 'a'
		}
		return '-'
	}, l.Host)
	return filepath.Join(l.Directory, "lease-"+safe)
}

func (l *Lease) Acquire(ctx context.Context) (func(), error) {
	if l.Host == "" {
		return nil, fmt.Errorf("acceptance: a lease names no host")
	}
	if err := os.MkdirAll(l.Directory, 0o755); err != nil {
		return nil, fmt.Errorf("acceptance: cannot hold the lease directory: %w", err)
	}
	file, err := os.OpenFile(l.Path(), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("acceptance: cannot open the lease of %s: %w", l.Host, err)
	}
	poll := l.Poll
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	for {
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return func() {
				_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
				_ = file.Close()
			}, nil
		} else if err != syscall.EWOULDBLOCK {
			_ = file.Close()
			return nil, fmt.Errorf("acceptance: cannot take the lease of %s: %w", l.Host, err)
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, fmt.Errorf("acceptance: another run holds the lease of %s: %w", l.Host, ctx.Err())
		case <-time.After(poll):
		}
	}
}
