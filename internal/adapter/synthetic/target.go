package synthetic

import (
	"bytes"
	"context"
	"errors"
	"os/exec"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
)

type LocalTarget struct{}

func (LocalTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if len(argv) == 0 {
		return adapter.Result{}, errors.New("synthetic: the target was given no command")
	}

	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if len(stdin) > 0 {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	err := command.Run()
	result := adapter.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	if err != nil {
		return adapter.Result{}, err
	}
	return result, nil
}
