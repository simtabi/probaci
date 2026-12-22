package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/relay"
)

// relayStart bounds how long a relay container may take to listen.
const relayStart = 30 * time.Second

func attachCLI(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout = stdin, stdout
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

// startRelay gives a job a way to the AI replay server and to nothing else. It
// starts a container on the job's own network, `none` included, that listens on its
// loopback and passes requests to local-ci through its stdin and stdout; the job
// then shares that container's network namespace. No route is added, so what the job
// could not reach before it still cannot.
func (c Container) startRelay(ctx context.Context, run func(context.Context, io.Writer, string, ...string) (int, error), s *Spec) (stop func(), err error) {
	if code, err := run(ctx, io.Discard, c.Bin, "image", "inspect", config.ToolsImage); err != nil || code != 0 {
		return nil, fmt.Errorf("that needs the local-ci tools image %s, built once with: %s", config.ToolsImage, config.ToolsImageBuild)
	}
	_, port, err := net.SplitHostPort(s.Replay)
	if err != nil {
		return nil, err
	}
	attach := c.Attach
	if attach == nil {
		attach = attachCLI
	}
	name := ContainerName(s.RunID, s.Job) + "-replay"
	args := []string{"run", "--rm", "-i", "--name", name,
		"--label", "local-ci.run=" + s.RunID, "--label", "local-ci.job=" + s.Job,
		"--network", strings.TrimPrefix(s.Network, "internal:"),
		"--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--read-only",
		"--pids-limit", "64", "--cpus", "0.5", "--memory", "256m",
		"--pull", "never", config.ToolsImage, "local-ci", "replay-relay", "--listen", net.JoinHostPort("127.0.0.1", port)}

	rctx, cancel := context.WithCancel(ctx)
	inR, inW := io.Pipe()   // answers, to the container's stdin
	outR, outW := io.Pipe() // requests, from its stdout
	exited := make(chan error, 1)
	go func() {
		err := attach(rctx, inR, outW, c.Bin, args...)
		_ = outW.Close()
		_ = inR.Close()
		exited <- err
	}()
	ready := make(chan struct{})
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		first := true
		_ = relay.Answer(outR, inW, s.Replay, func() {
			if first {
				first = false
				close(ready)
			}
		})
		_ = outR.Close()
	}()
	stop = func() {
		_ = inW.Close() // the relay ends when its stdin does
		cancel()
		rmctx, done := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = run(rmctx, io.Discard, c.Bin, "rm", "-f", name)
		done()
		<-answered
	}
	timer := time.NewTimer(relayStart)
	defer timer.Stop()
	select {
	case <-ready:
		s.join = name
		return stop, nil
	case err = <-exited:
		err = errors.Join(errors.New("the relay container stopped; the tools image may be older than this local-ci, so build it again: "+config.ToolsImageBuild), err)
	case <-timer.C:
		err = fmt.Errorf("the relay container was not listening after %s", relayStart)
	case <-ctx.Done():
		err = ctx.Err()
	}
	stop()
	return nil, err
}
