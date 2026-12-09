package sshroute

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	DefaultPort    = 22
	DefaultTimeout = 30 * time.Second

	forbiddenCharacters = ";|&$`<>()\\'\"\n\r\t "
)

var (
	ErrHostKeyMismatch   = errors.New("sshroute: the presented host key does not match the inventory fingerprint")
	ErrNoFingerprint     = errors.New("sshroute: no inventory host key fingerprint is pinned")
	ErrNoSigner          = errors.New("sshroute: no manager account private key is available")
	ErrNoHost            = errors.New("sshroute: no host name is addressed")
	ErrForbiddenArgument = errors.New("sshroute: an argument carries a character the remote shell would interpret")
	ErrCommandNotStarted = errors.New("sshroute: the remote command did not start")
)

type Target struct {
	DNSName     string
	Port        int
	User        string
	Fingerprint string
	Signer      ssh.Signer
	Timeout     time.Duration
}

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

type Route struct {
	client   *ssh.Client
	hostKey  ssh.PublicKey
	address  string
	identity string
}

func Dial(ctx context.Context, target Target) (*Route, error) {
	if strings.TrimSpace(target.DNSName) == "" {
		return nil, ErrNoHost
	}
	if strings.TrimSpace(target.Fingerprint) == "" {
		return nil, ErrNoFingerprint
	}
	if target.Signer == nil {
		return nil, ErrNoSigner
	}

	port := target.Port
	if port == 0 {
		port = DefaultPort
	}
	timeout := target.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	address := net.JoinHostPort(target.DNSName, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: timeout}
	connection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("sshroute: cannot reach %s: %w", target.DNSName, err)
	}

	var accepted ssh.PublicKey
	config := &ssh.ClientConfig{
		User:            target.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(target.Signer)},
		HostKeyCallback: pin(target.Fingerprint, &accepted),
		Timeout:         timeout,
	}

	handshakeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if deadline, ok := handshakeCtx.Deadline(); ok {
		_ = connection.SetDeadline(deadline)
	}

	clientConn, channels, requests, err := ssh.NewClientConn(connection, address, config)
	if err != nil {
		_ = connection.Close()
		return nil, handshakeFailure(err)
	}
	_ = connection.SetDeadline(time.Time{})

	return &Route{
		client:   ssh.NewClient(clientConn, channels, requests),
		hostKey:  accepted,
		address:  address,
		identity: target.User + "@" + target.DNSName,
	}, nil
}

func pin(fingerprint string, accepted *ssh.PublicKey) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		presented := ssh.FingerprintSHA256(key)
		if presented != fingerprint {
			return fmt.Errorf("%w: the host presented %s", ErrHostKeyMismatch, presented)
		}
		*accepted = key
		return nil
	}
}

func handshakeFailure(err error) error {
	if errors.Is(err, ErrHostKeyMismatch) {
		return err
	}
	return fmt.Errorf("sshroute: the host key exchange failed: %w", err)
}

func (r *Route) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}

func (r *Route) Address() string {
	if r == nil {
		return ""
	}
	return r.address
}

func (r *Route) Identity() string {
	if r == nil {
		return ""
	}
	return r.identity
}

func (r *Route) HostKey() ssh.PublicKey {
	if r == nil {
		return nil
	}
	return r.hostKey
}

func (r *Route) Run(ctx context.Context, argv []string, stdin []byte) (Result, error) {
	if len(argv) == 0 {
		return Result{}, ErrCommandNotStarted
	}
	for _, argument := range argv {
		if argument == "" || strings.ContainsAny(argument, forbiddenCharacters) {
			return Result{}, fmt.Errorf("%w: %q", ErrForbiddenArgument, argument)
		}
	}

	session, err := r.client.NewSession()
	if err != nil {
		return Result{}, fmt.Errorf("sshroute: cannot open a session: %w", err)
	}
	defer func() { _ = session.Close() }()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	if stdin != nil {
		session.Stdin = bytes.NewReader(stdin)
	}

	if err := session.Start(strings.Join(argv, " ")); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrCommandNotStarted, err)
	}

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()

	select {
	case err := <-done:
		return Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode(err)}, nil
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		<-done
		return Result{Stdout: stdout.String(), Stderr: stderr.String()}, fmt.Errorf("sshroute: the remote command was abandoned: %w", ctx.Err())
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus()
	}
	return -1
}
