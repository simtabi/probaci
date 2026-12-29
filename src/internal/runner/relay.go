package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/relay"
)

// relayStart bounds how long a relay container may take to listen.
const relayStart = 30 * time.Second

func attachCLI(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var said bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &said
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	// What the runtime and the relay complain of is the only sign of why it did not start.
	if text := strings.TrimSpace(said.String()); err != nil && text != "" {
		lines := strings.Split(text, "\n")
		err = fmt.Errorf("%w: %s", err, strings.Join(lines[max(0, len(lines)-5):], "; "))
	}
	return err
}

// startRelay gives a job a way to the AI replay server and to nothing else. It
// starts a container on the job's own network, `none` included, that listens on its
// loopback and passes requests to probaci through its stdin and stdout; the job
// then shares that container's network namespace. No route is added, so what the job
// could not reach before it still cannot.
func (c Container) startRelay(ctx context.Context, run runFunc, s *Spec) (stop func(), err error) {
	if code, err := run(ctx, io.Discard, c.Bin, "image", "inspect", config.ToolsImage); err != nil || code != 0 {
		return nil, fmt.Errorf("that needs the probaci tools image %s, built once with: %s", config.ToolsImage, config.ToolsImageBuild)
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
	args := append([]string{"run", "--rm", "-i", "--name", name, "--label", "probaci.job=" + s.Job}, Labels(s.RunID)...)
	args = append(args, c.user()...)
	args = append(args,
		"--network", strings.TrimPrefix(s.Network, "internal:"),
		"--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--read-only",
		"--pids-limit", "64", "--cpus", "0.5", "--memory", "256m",
		"--pull", "never", config.ToolsImage, "probaci", "replay-relay", "--listen", net.JoinHostPort("127.0.0.1", port))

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
		_ = relay.Answer(rctx, outR, inW, s.Replay, func() {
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
		_, _ = run(rmctx, io.Discard, c.Bin, "rm", "-f", "-v", name)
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
		err = errors.Join(errors.New("the relay container stopped; the tools image may be older than this probaci, so build it again: "+config.ToolsImageBuild), err)
	case <-timer.C:
		stop()
		return nil, errors.Join(fmt.Errorf("the relay container was not listening after %s", relayStart), <-exited)
	case <-ctx.Done():
		err = ctx.Err()
	}
	stop()
	return nil, err
}
