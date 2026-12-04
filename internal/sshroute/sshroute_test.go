package sshroute_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

type host struct {
	address     string
	fingerprint string
	listener    net.Listener

	mu                 sync.Mutex
	executed           []string
	stdin              []byte
	passwordAttempts   int
	keyboardAttempts   int
	publicKeyAttempts  int
	answered           string
	answeredErr        string
	status             int
	authorized         ssh.PublicKey
	closeAfterSessions int
}

func newHost(t *testing.T, authorized ssh.PublicKey) *host {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("build the host signer: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	server := &host{
		address:     listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		listener:    listener,
		authorized:  authorized,
		status:      0,
	}
	go server.serve(t, signer)
	return server
}

func (h *host) serve(t *testing.T, signer ssh.Signer) {
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			h.mu.Lock()
			h.publicKeyAttempts++
			h.mu.Unlock()
			if h.authorized != nil && bytes.Equal(key.Marshal(), h.authorized.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("the presented key is not authorized")
		},
		PasswordCallback: func(_ ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			h.mu.Lock()
			h.passwordAttempts++
			h.mu.Unlock()
			return nil, fmt.Errorf("password authentication is refused")
		},
		KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, _ ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			h.mu.Lock()
			h.keyboardAttempts++
			h.mu.Unlock()
			return nil, fmt.Errorf("keyboard-interactive authentication is refused")
		},
	}
	config.AddHostKey(signer)

	for {
		connection, err := h.listener.Accept()
		if err != nil {
			return
		}
		go h.handle(t, connection, config)
	}
}

func (h *host) handle(t *testing.T, connection net.Conn, config *ssh.ServerConfig) {
	_, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		_ = connection.Close()
		return
	}
	go ssh.DiscardRequests(requests)

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions are served")
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			return
		}
		go h.session(t, channel, channelRequests)
	}
}

func (h *host) session(t *testing.T, channel ssh.Channel, requests <-chan *ssh.Request) {
	for request := range requests {
		if request.Type != "exec" {
			if request.WantReply {
				_ = request.Reply(false, nil)
			}
			continue
		}
		command := string(request.Payload[4:])
		if request.WantReply {
			_ = request.Reply(true, nil)
		}

		input, _ := io.ReadAll(channel)

		h.mu.Lock()
		h.executed = append(h.executed, command)
		h.stdin = append(h.stdin, input...)
		answered, failure, status := h.answered, h.answeredErr, h.status
		h.mu.Unlock()

		if answered != "" {
			_, _ = channel.Write([]byte(answered))
		}
		if failure != "" {
			_, _ = channel.Stderr().Write([]byte(failure))
		}
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: uint32(status)}))
		_ = channel.Close()
		return
	}
}

func (h *host) answers(stdout, stderr string, status int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answered, h.answeredErr, h.status = stdout, stderr, status
}

func (h *host) commands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.executed...)
}

func (h *host) input() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.stdin)
}

func (h *host) attempts() (password, keyboard, publicKey int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.passwordAttempts, h.keyboardAttempts, h.publicKeyAttempts
}

func clientSigner(t *testing.T) ssh.Signer {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the principal key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("build the principal signer: %v", err)
	}
	return signer
}

func targetOf(t *testing.T, server *host, signer ssh.Signer, fingerprint string) sshroute.Target {
	t.Helper()

	_, port, err := net.SplitHostPort(server.address)
	if err != nil {
		t.Fatalf("split the host address: %v", err)
	}
	number := 0
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the host port: %v", err)
	}
	return sshroute.Target{
		DNSName:     "localhost",
		Port:        number,
		User:        "odh-manager",
		Fingerprint: fingerprint,
		Signer:      signer,
		Timeout:     10 * time.Second,
	}
}

func TestAHostWhoseKeyDoesNotMatchTheInventoryFingerprintIsRefusedBeforeAnySession(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())

	other := clientSigner(t)
	target := targetOf(t, server, signer, ssh.FingerprintSHA256(other.PublicKey()))

	route, err := sshroute.Dial(context.Background(), target)
	if !errors.Is(err, sshroute.ErrHostKeyMismatch) {
		t.Fatalf("dial error = %v, want the host key mismatch", err)
	}
	if route != nil {
		t.Fatal("a refused host key returned a route")
	}
	if commands := server.commands(); len(commands) != 0 {
		t.Fatalf("executed commands = %v, want none before the key is accepted", commands)
	}
}

func TestTheRouteAuthenticatesWithAPublicKeyAndOffersNoPasswordPath(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())

	route, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, server.fingerprint))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = route.Close() })

	password, keyboard, publicKey := server.attempts()
	if password != 0 || keyboard != 0 {
		t.Fatalf("password attempts = %d, keyboard-interactive attempts = %d, want none", password, keyboard)
	}
	if publicKey == 0 {
		t.Fatal("the host recorded no public key authentication")
	}
}

func TestAKeyTheHostDoesNotAdmitIsRefusedWithoutFallingBackToAPassword(t *testing.T) {
	admitted := clientSigner(t)
	server := newHost(t, admitted.PublicKey())

	refused := clientSigner(t)
	route, err := sshroute.Dial(context.Background(), targetOf(t, server, refused, server.fingerprint))
	if err == nil {
		_ = route.Close()
		t.Fatal("a key the host does not admit opened a route")
	}
	password, keyboard, _ := server.attempts()
	if password != 0 || keyboard != 0 {
		t.Fatalf("password attempts = %d, keyboard-interactive attempts = %d, want none", password, keyboard)
	}
}

func TestTheRouteRunsTheGivenArgumentVectorAndReportsItsExitStatus(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())
	server.answers("LoadState=loaded\n", "", 0)

	route, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, server.fingerprint))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = route.Close() })

	argv := []string{"/usr/bin/systemctl", "show", "odh-agent-enroll.service", "--property=LoadState"}
	result, err := route.Run(context.Background(), argv, nil)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Stdout != "LoadState=loaded\n" || result.ExitCode != 0 {
		t.Fatalf("result = %+v, want the loaded unit and exit status 0", result)
	}
	if commands := server.commands(); len(commands) != 1 || commands[0] != strings.Join(argv, " ") {
		t.Fatalf("executed commands = %v, want the joined argument vector", commands)
	}
}

func TestARefusedCommandCarriesItsStandardErrorAndExitStatus(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())
	server.answers("", "sudo: a password is required\n", 1)

	route, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, server.fingerprint))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = route.Close() })

	result, err := route.Run(context.Background(), []string{"/usr/bin/sudo", "-n", "/usr/bin/systemctl", "start", "odh-agent-enroll.service"}, nil)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.ExitCode != 1 || !strings.Contains(result.Stderr, "a password is required") {
		t.Fatalf("result = %+v, want exit status 1 and the refusal on standard error", result)
	}
}

func TestTheRouteCarriesTheStagedContentOnStandardInput(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())
	server.answers("", "", 0)

	route, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, server.fingerprint))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = route.Close() })

	argv := []string{"/usr/bin/dd", "of=/var/lib/odh-manager/bootstrap/enrollment-token", "status=none"}
	if _, err := route.Run(context.Background(), argv, []byte("an-issued-token\n")); err != nil {
		t.Fatalf("run: %v", err)
	}
	if server.input() != "an-issued-token\n" {
		t.Fatalf("standard input = %q, want the staged content", server.input())
	}
	if commands := server.commands(); len(commands) != 1 || commands[0] != strings.Join(argv, " ") {
		t.Fatalf("executed commands = %v, want the staged write", commands)
	}
}

func TestAnArgumentTheRemoteShellWouldInterpretIsRefusedBeforeTheCommandStarts(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())

	route, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, server.fingerprint))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = route.Close() })

	_, err = route.Run(context.Background(), []string{"/usr/bin/systemctl", "start", "odh-agent.service;id"}, nil)
	if !errors.Is(err, sshroute.ErrForbiddenArgument) {
		t.Fatalf("run error = %v, want the forbidden argument", err)
	}
	if commands := server.commands(); len(commands) != 0 {
		t.Fatalf("executed commands = %v, want none", commands)
	}
}

func TestTheRouteRefusesToDialWithoutAPinnedFingerprintOrAKey(t *testing.T) {
	signer := clientSigner(t)
	server := newHost(t, signer.PublicKey())

	if _, err := sshroute.Dial(context.Background(), targetOf(t, server, signer, "")); !errors.Is(err, sshroute.ErrNoFingerprint) {
		t.Fatalf("dial error = %v, want the missing fingerprint", err)
	}

	withoutKey := targetOf(t, server, nil, server.fingerprint)
	if _, err := sshroute.Dial(context.Background(), withoutKey); !errors.Is(err, sshroute.ErrNoSigner) {
		t.Fatalf("dial error = %v, want the missing key", err)
	}

	withoutHost := targetOf(t, server, signer, server.fingerprint)
	withoutHost.DNSName = ""
	if _, err := sshroute.Dial(context.Background(), withoutHost); !errors.Is(err, sshroute.ErrNoHost) {
		t.Fatalf("dial error = %v, want the missing host name", err)
	}
}

func TestTheRouteOffersNoPasswordKeyboardInteractiveOrKnownHostsPath(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("read the package sources: %v", err)
	}
	if len(sources) == 0 {
		t.Fatal("no package source was read")
	}

	forbidden := []string{"ssh.Password", "ssh.PasswordCallback", "ssh.KeyboardInteractive", "ssh.GSSAPIWithMICAuthMethod", "ssh.InsecureIgnoreHostKey", "knownhosts"}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, token := range forbidden {
			if strings.Contains(string(source), token) {
				t.Fatalf("%s names %s", name, token)
			}
		}
	}
}
