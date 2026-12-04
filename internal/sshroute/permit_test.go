package sshroute_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const germanDenial = "sudo: Ein Passwort ist notwendig\n"

type probeRoute struct {
	answer sshroute.Result
	err    error
	asked  [][]string
}

func (p *probeRoute) Run(_ context.Context, argv []string, _ []byte) (sshroute.Result, error) {
	p.asked = append(p.asked, argv)
	return p.answer, p.err
}

func TestTheProbeExitStatusDecidesTheRefusalAndSudosTextIsNeverRead(t *testing.T) {
	command := entry.Systemctl("restart", "odh-namenode-nn1.service")

	cases := []struct {
		name   string
		answer sshroute.Result
		err    error
		want   sshroute.Permit
	}{
		{name: "an entry sudo does not permit, denied in German", answer: sshroute.Result{ExitCode: 1, Stderr: germanDenial}, want: sshroute.PermitDenied},
		{name: "an entry sudo permits whose command failed", answer: sshroute.Result{ExitCode: 0}, want: sshroute.PermitGranted},
		{name: "an entry sudo permits although the probe wrote a German denial", answer: sshroute.Result{ExitCode: 0, Stderr: germanDenial}, want: sshroute.PermitGranted},
		{name: "a probe that exited with a status of its own", answer: sshroute.Result{ExitCode: 2, Stderr: germanDenial}, want: sshroute.PermitUnknown},
		{name: "a probe the route could not run", err: errors.New("sshroute: the remote command did not start"), want: sshroute.PermitUnknown},
	}
	for _, item := range cases {
		route := &probeRoute{answer: item.answer, err: item.err}
		result, err := route.Run(context.Background(), command.PermitProbeArgv(), nil)
		if len(route.asked) != 1 {
			t.Fatalf("%s: the route ran %d commands, want exactly one probe", item.name, len(route.asked))
		}
		if got := sshroute.PermitOf(result, err); got != item.want {
			t.Fatalf("%s: permit = %v, want %v", item.name, got, item.want)
		}
	}
}
