package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// closeWait is how long Close lets a child finish its open replies after its stdin closes, before Close kills it.
const closeWait = 2 * time.Second

// restartWait is how long after a crash the client refuses to start the child again, so a child that crashes at start does not run in a tight loop.
const restartWait = 5 * time.Second

// libraryVariables are the variables of the library that every child gets, so it can find programs, its home, its locale and a temporary folder.
var libraryVariables = []string{"PATH", "HOME", "LANG", "TMPDIR"}

// StdioMount describes a local program that serves the protocol on its stdin and stdout.
type StdioMount struct {
	// Command is the program and its arguments.
	Command []string
	// Dir is the child's working folder, and empty means the folder of the library process.
	Dir string
	// Env holds the mount's own variables as KEY=value entries.
	// The child gets them with the library's PATH, HOME, LANG and TMPDIR, and inherits no other variable.
	Env []string
	// Stderr receives the child's stderr with each line prefixed by "[<Name>] ", and nil discards it.
	Stderr io.Writer
	// Name is the mount name that error messages and the stderr prefix use.
	Name string
}

// StdioClient sends requests to one child process, which it starts at the first request and keeps running.
type StdioClient struct {
	mount StdioMount
	// life ends when Close gives up waiting for the child. Its end kills the child and refuses a new start.
	life     context.Context
	stopLife context.CancelFunc
	// mu guards child, crashedAt and lastID, and the pending map of the child.
	mu sync.Mutex
	// child is the running child, and nil before the first request and after the child exits.
	child *stdioChild
	// crashedAt is when the last child exited, and zero when no child has exited.
	crashedAt time.Time
	// lastID counts the requests sent to any child, so each open request has its own wire id.
	lastID uint64
}

// stdioChild is one run of the mount's command.
type stdioChild struct {
	cmd *exec.Cmd
	// writeMu keeps the request lines of concurrent callers apart on stdin.
	writeMu sync.Mutex
	stdin   io.WriteCloser
	// pending maps the wire id of each open request to the channel that gets its reply.
	pending map[string]chan protocol.Reply
	// done closes after the child exited and every pending request got a reply.
	done chan struct{}
	// waitErr is the exit error of the child, set before done closes.
	waitErr error
}

// NewStdioClient returns a client for m. It starts no process until the first request.
func NewStdioClient(m StdioMount) *StdioClient {
	life, stopLife := context.WithCancel(context.Background())
	return &StdioClient{mount: m, life: life, stopLife: stopLife}
}

// Handle sends req to the child, starting the child when it is not running, and returns the child's reply.
// The reply is kind unavailable when the child cannot start, exits first or exited less than 5 s ago.
// It is kind too_large when the child writes a line over 8 MiB, and kind timeout when req's timeout passes first.
func (c *StdioClient) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	ctx, cancel := context.WithTimeout(ctx, protocol.Timeout(req))
	defer cancel()
	child, wireID, replies, err := c.register()
	if err != nil {
		return protocol.Failure(req, c.failure(protocol.KindUnavailable, err))
	}
	defer c.forget(child, wireID)
	wireReq := req
	wireReq.ID = wireID
	line, err := json.Marshal(wireReq)
	if err != nil {
		return protocol.Failure(req, c.failure(protocol.KindInternal, err))
	}
	child.writeMu.Lock()
	_, err = child.stdin.Write(append(line, '\n'))
	child.writeMu.Unlock()
	if err != nil {
		return protocol.Failure(req, c.failure(protocol.KindUnavailable, err))
	}
	select {
	case reply := <-replies:
		reply.ID = req.ID
		return reply
	case <-ctx.Done():
		return protocol.Failure(req, c.failure(protocol.KindTimeout, errors.New("the deadline passed before the reply")))
	}
}

// Close closes the child's stdin, waits up to 2 s for the child to exit, then kills it.
// It returns the child's exit error, and nil when no child runs. A request after Close fails with kind unavailable.
func (c *StdioClient) Close() error {
	defer c.stopLife()
	c.mu.Lock()
	child := c.child
	c.mu.Unlock()
	if child == nil {
		return nil
	}
	_ = child.stdin.Close()
	select {
	case <-child.done:
	case <-time.After(closeWait):
		c.stopLife()
		<-child.done
	}
	return child.waitErr
}

// register returns the running child, starting it when needed, with a new wire id and the channel that gets the reply to it.
func (c *StdioClient) register() (*stdioChild, string, chan protocol.Reply, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.child == nil {
		if time.Since(c.crashedAt) < restartWait {
			return nil, "", nil, errors.New("restarting")
		}
		child, err := c.start()
		if err != nil {
			return nil, "", nil, err
		}
		c.child = child
	}
	c.lastID++
	wireID := strconv.FormatUint(c.lastID, 10)
	replies := make(chan protocol.Reply, 1)
	c.child.pending[wireID] = replies
	return c.child, wireID, replies, nil
}

// forget drops the request wireID, so a late reply to it is ignored.
func (c *StdioClient) forget(child *stdioChild, wireID string) {
	c.mu.Lock()
	delete(child.pending, wireID)
	c.mu.Unlock()
}

// start runs the mount's command and a goroutine that reads its replies. The caller holds mu.
func (c *StdioClient) start() (*stdioChild, error) {
	if len(c.mount.Command) == 0 {
		return nil, errors.New("the mount has no command")
	}
	cmd := exec.CommandContext(c.life, c.mount.Command[0], c.mount.Command[1:]...)
	cmd.Dir = c.mount.Dir
	cmd.Env = childEnv(c.mount.Env)
	if c.mount.Stderr != nil {
		cmd.Stderr = &linePrefixer{w: c.mount.Stderr, prefix: []byte("[" + c.mount.Name + "] ")}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	child := &stdioChild{cmd: cmd, stdin: stdin, pending: map[string]chan protocol.Reply{}, done: make(chan struct{})}
	go c.readReplies(child, stdout)
	return child, nil
}

// childEnv returns the environment of a child: the library's PATH, HOME, LANG and TMPDIR when they are set, then the mount's entries.
// The result is never nil, because a nil Env makes os/exec pass the library's whole environment.
func childEnv(mountEnv []string) []string {
	env := []string{}
	for _, name := range libraryVariables {
		if value, found := os.LookupEnv(name); found {
			env = append(env, name+"="+value)
		}
	}
	return append(env, mountEnv...)
}

// linePrefixer writes the prefix before each line that it passes on to w.
// os/exec calls Write from one goroutine, so linePrefixer needs no lock.
type linePrefixer struct {
	w      io.Writer
	prefix []byte
	// midLine is true when the last write ended without a line end.
	midLine bool
}

func (p *linePrefixer) Write(b []byte) (int, error) {
	var out []byte
	for rest := b; len(rest) > 0; {
		if !p.midLine {
			out = append(out, p.prefix...)
		}
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			out = append(out, rest...)
			p.midLine = true
			break
		}
		out = append(out, rest[:end+1]...)
		rest = rest[end+1:]
		p.midLine = false
	}
	if _, err := p.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}

// readReplies hands each reply line of child to the request with its wire id, until the child's stdout ends or holds a line over 8 MiB.
// Then it fails every pending request, with kind too_large after a long line and kind unavailable otherwise, so no caller waits for a child that is gone.
func (c *StdioClient) readReplies(child *stdioChild, stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(nil, protocol.MaxReplyBytes+1)
	for scanner.Scan() {
		var reply protocol.Reply
		if json.Unmarshal(scanner.Bytes(), &reply) != nil {
			continue
		}
		c.mu.Lock()
		if replies, found := child.pending[reply.ID]; found {
			replies <- reply
			delete(child.pending, reply.ID)
		}
		c.mu.Unlock()
	}
	kind, cause := protocol.KindUnavailable, errors.New("the child exited")
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		kind, cause = protocol.KindTooLarge, fmt.Errorf("the child wrote a reply line over %d bytes", protocol.MaxReplyBytes)
	}
	_ = child.cmd.Process.Kill()
	child.waitErr = child.cmd.Wait()
	c.mu.Lock()
	c.crashedAt = time.Now()
	for wireID, replies := range child.pending {
		replies <- protocol.Failure(protocol.Request{ID: wireID}, c.failure(kind, cause))
		delete(child.pending, wireID)
	}
	if c.child == child {
		c.child = nil
	}
	c.mu.Unlock()
	close(child.done)
}

// failure returns a protocol error whose message names the mount.
func (c *StdioClient) failure(kind protocol.Kind, err error) *protocol.Error {
	return &protocol.Error{Kind: kind, Message: fmt.Sprintf("stdio mount %s: %s", c.mount.Name, err)}
}

// ServeStdio answers each request line of r with one reply line on w, until r ends.
// It handles requests at the same time, so replies may come in any order, and it returns after the last reply.
func ServeStdio(ctx context.Context, h protocol.Handler, r io.Reader, w io.Writer) error {
	var (
		wg       sync.WaitGroup
		writeMu  sync.Mutex
		writeErr error
	)
	write := func(reply protocol.Reply) {
		line, err := json.Marshal(reply)
		if err != nil {
			line, _ = json.Marshal(protocol.Failure(protocol.Request{ID: reply.ID}, &protocol.Error{Kind: protocol.KindInternal, Message: "encode the reply"}))
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := w.Write(append(line, '\n')); err != nil && writeErr == nil {
			writeErr = err
		}
	}
	reader := bufio.NewReader(r)
	for {
		line, err := readLine(reader, protocol.MaxRequestBytes)
		if errors.Is(err, errLineTooLong) {
			message := fmt.Sprintf("the request is larger than %d bytes", protocol.MaxRequestBytes)
			write(protocol.Failure(protocol.Request{}, &protocol.Error{Kind: protocol.KindTooLarge, Message: message}))
			continue
		}
		if err != nil {
			wg.Wait()
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return errors.Join(err, writeErr)
		}
		req, ok := decodeRequest(line)
		if !ok {
			write(protocol.Failure(protocol.Request{}, &protocol.Error{Kind: protocol.KindBadRequest, Message: "the line must be a JSON request envelope"}))
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			write(h.Handle(ctx, req))
		}()
	}
}

// errLineTooLong reports a line over its size limit, after readLine skipped the rest of the line.
var errLineTooLong = errors.New("the line is over its size limit")

// readLine returns the next line of r without its line end, or io.EOF when r holds no more data.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, bytes.TrimSuffix(chunk, []byte("\n"))...)
		// readLine keeps no more than limit bytes, so a line without an end cannot fill the memory.
		if len(line) > limit {
			tooLong, line = true, line[:0]
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case tooLong:
			return nil, errLineTooLong
		case err == nil || (errors.Is(err, io.EOF) && len(line) > 0):
			return line, nil
		default:
			return nil, err
		}
	}
}
