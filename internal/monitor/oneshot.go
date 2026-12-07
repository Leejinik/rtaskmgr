package monitor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"rtaskmgr/internal/host"
)

// OneShot is a short-lived SSH connection for a single lookup, outside the
// monitoring sessions: "서버에서 불러오기" has to work for a cluster that is not
// connected yet (or not even saved). It dials exactly like a monitoring session —
// the same jump-host routes, tried in the same order — and elevates the same way
// (sudo -S with the login password), but keeps nothing running afterwards.
type OneShot struct {
	client   *ssh.Client
	ups      []*ssh.Client
	password string
	once     sync.Once

	Via  string // hops the route went through ("" = direct)
	Root bool   // logged in as root
	Sudo bool   // sudo -S with the login password works
}

// OpenOneShot connects to h. resolve looks up jump hosts by id; nil uses the
// manager's resolver (the saved host list). ctx bounds the whole opening —
// dialing (abandoned and closed if it finishes late) and the root/sudo probes.
func (m *Manager) OpenOneShot(ctx context.Context, h host.Host, resolve HostResolver) (*OneShot, error) {
	if resolve == nil {
		resolve = m.resolveHost
	}
	paths, err := jumpPaths(h, resolve)
	if err != nil {
		return nil, err
	}
	type dialed struct {
		client *ssh.Client
		ups    []*ssh.Client
		via    string
		err    error
	}
	ch := make(chan dialed, 1)
	go func() {
		c, ups, via, err := dialWithFallback(paths)
		ch <- dialed{c, ups, via, err}
	}()
	var d dialed
	select {
	case d = <-ch:
	case <-ctx.Done():
		go func() { // close a connection that arrives after the caller gave up
			if late := <-ch; late.err == nil {
				(&OneShot{client: late.client, ups: late.ups}).Close()
			}
		}()
		return nil, fmt.Errorf("시간 초과: %w", ctx.Err())
	}
	if d.err != nil {
		return nil, d.err
	}
	o := &OneShot{client: d.client, ups: d.ups, password: h.Password, Via: d.via}
	if out, err := o.run(ctx, "id -u", false); err == nil {
		o.Root = strings.TrimSpace(out) == "0"
	}
	if !o.Root && h.Password != "" {
		// Same probe as sudoWorks, but bounded by ctx.
		out, _ := o.run(ctx, "id -u", true)
		for _, line := range strings.Split(out, "\n") {
			o.Sudo = o.Sudo || strings.TrimSpace(line) == "0"
		}
	}
	if ctx.Err() != nil {
		o.Close()
		return nil, fmt.Errorf("시간 초과: %w", ctx.Err())
	}
	return o, nil
}

// Elevated reports whether Run executes as root.
func (o *OneShot) Elevated() bool { return o.Root || o.Sudo }

// Run executes script (elevated when possible) and returns its stdout. Closing
// the connection is what unblocks a hung command, so a cancelled ctx closes it.
func (o *OneShot) Run(ctx context.Context, script string) (string, error) {
	return o.run(ctx, script, !o.Root && o.Sudo)
}

func (o *OneShot) run(ctx context.Context, script string, sudo bool) (string, error) {
	sess, err := o.client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, o.Close)
	defer stop()
	cmd := "bash -c " + shellQuote(script)
	if sudo {
		sess.Stdin = strings.NewReader(o.password + "\n")
		cmd = "sudo -S -p '' bash -c " + shellQuote(script)
	}
	out, err := sess.Output(cmd)
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("시간 초과: %w", ctx.Err())
	}
	return string(out), err
}

// Close drops the connection and every tunnel it rode through.
func (o *OneShot) Close() {
	o.once.Do(func() {
		o.client.Close()
		for _, c := range o.ups {
			c.Close()
		}
	})
}

// runPlain executes script as the login user, feeding stdin when given, and
// returns stdout and stderr together.
func (o *OneShot) runPlain(ctx context.Context, script string, stdin io.Reader) (string, error) {
	sess, err := o.client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, o.Close)
	defer stop()
	if stdin != nil {
		sess.Stdin = stdin
	}
	out, err := sess.CombinedOutput("bash -c " + shellQuote(script))
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("시간 초과: %w", ctx.Err())
	}
	return string(out), err
}

// stream executes script (elevated when asked and possible) and hands every stdout
// line to onLine as it arrives. stderr is kept apart so a warning is never taken
// for a record. exit is the remote exit status (-1 when there is none). A
// cancelled ctx closes the connection, which is what unblocks a hung command.
func (o *OneShot) stream(ctx context.Context, script string, elevated bool, onLine func(string)) (stdout, stderr string, exit int, err error) {
	exit = -1
	sess, err := o.client.NewSession()
	if err != nil {
		return "", "", exit, err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, o.Close)
	defer stop()
	cmd := "bash -c " + shellQuote(script)
	if elevated && !o.Root && o.Sudo {
		sess.Stdin = strings.NewReader(o.password + "\n")
		cmd = "sudo -S -p '' bash -c " + shellQuote(script)
	}
	pipe, err := sess.StdoutPipe()
	if err != nil {
		return "", "", exit, err
	}
	var errBuf bytes.Buffer
	sess.Stderr = &errBuf
	if err := sess.Start(cmd); err != nil {
		return "", "", exit, err
	}
	var out strings.Builder
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		out.WriteString(line)
		out.WriteByte('\n')
		if onLine != nil {
			onLine(line)
		}
	}
	err = sess.Wait()
	var ee *ssh.ExitError
	switch {
	case err == nil:
		exit = 0
	case errors.As(err, &ee):
		exit = ee.ExitStatus()
		err = nil // a non-zero exit is the script's verdict, not a transport failure
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("시간 초과: %w", ctx.Err())
	}
	return out.String(), errBuf.String(), exit, err
}
