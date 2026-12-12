package acceptance

import (
	"context"
	"fmt"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type HostTarget interface {
	Exec(ctx context.Context, user string, stdin []byte, argv []string) (sshroute.Result, error)
	Stage(name string, content []byte)
	InstallFile(name string, destination string, content []byte, mode string)
	AccountOf(name string) string
}

type Route interface {
	Run(ctx context.Context, argv []string, stdin []byte) (sshroute.Result, error)
	Close() error
}

type Dialer func(ctx context.Context, target sshroute.Target) (Route, error)

func SSH() Dialer {
	return func(ctx context.Context, target sshroute.Target) (Route, error) {
		route, err := sshroute.Dial(ctx, target)
		if err != nil {
			return nil, err
		}
		return route, nil
	}
}

type Floor string

const (
	FloorEL8 Floor = "el8"
	FloorEL9 Floor = "el9"
)

const (
	TierT0 = "T0"
	TierT1 = "T1"
)

func TierOf(target HostTarget) string {
	if _, carried := target.(*Guest); carried {
		return TierT1
	}
	return TierT0
}

func ParseFloor(osRelease string) (Floor, error) {
	fields := map[string]string{}
	for _, line := range strings.Split(osRelease, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		fields[key] = strings.Trim(value, `"`)
	}
	if platform, carried := fields["PLATFORM_ID"]; carried {
		if name, cut := strings.CutPrefix(platform, "platform:"); cut {
			switch Floor(name) {
			case FloorEL8, FloorEL9:
				return Floor(name), nil
			}
		}
	}
	if version, carried := fields["VERSION_ID"]; carried {
		major, _, _ := strings.Cut(version, ".")
		switch major {
		case "8":
			return FloorEL8, nil
		case "9":
			return FloorEL9, nil
		}
	}
	return "", fmt.Errorf("the host names no admitted floor in its os-release: %s", strings.Join(strings.Fields(osRelease), " "))
}
