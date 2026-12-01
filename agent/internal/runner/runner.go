// Package runner executes shell commands, streaming each output line to
// the wsstream hub in real time and persisting a full copy to a log file
// so history survives past the live WebSocket session (this is the whole
// point: "check the logs" should never be a hassle again).
package runner

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"time"

	"github.com/google/uuid"

	"deployhelper/agent/internal/privileged"
	"deployhelper/agent/internal/wsstream"
)

type Runner struct {
	Hub    *wsstream.Hub
	LogDir string
}

func New(hub *wsstream.Hub, logDir string) *Runner {
	_ = os.MkdirAll(logDir, 0o755)
	return &Runner{Hub: hub, LogDir: logDir}
}

// Result is returned once the command has finished.
type Result struct {
	JobID   string
	LogPath string
	Code    int
	Err     error
}

// BaseEnv is the process environment plus a HOME, which systemd omits for
// services without User=; tools like Go and npm need it for their caches.
func BaseEnv() []string {
	env := os.Environ()
	if os.Getenv("HOME") == "" {
		if u, err := user.Current(); err == nil && u.HomeDir != "" {
			env = append(env, "HOME="+u.HomeDir)
		}
	}
	return env
}

// NewJobID generates a job id the caller can hand back to the client
// (e.g. in an HTTP response) before the job has finished, so the UI knows
// which /ws?job= to connect to right away.
func NewJobID() string {
	return uuid.NewString()
}

// LogPath returns where a job's log file lives/will live, so callers can
// record it before (or without) blocking on the run finishing.
func (r *Runner) LogPath(jobID string) string {
	return filepath.Join(r.LogDir, fmt.Sprintf("%s.log", jobID))
}

// RunScript runs `bash -c script` in workdir with the given extra env vars
// (in "KEY=VALUE" form, appended to the current process env), streaming
// output live and blocking until it exits. Call it from a goroutine if you
// don't want to block the HTTP handler. jobID should come from NewJobID().
func (r *Runner) RunScript(ctx context.Context, jobID, script, workdir string, extraEnv []string) Result {
	return r.RunScriptSudo(ctx, jobID, script, workdir, extraEnv, "")
}

// RunScriptSudo is RunScript, but when sudoPassword is set and the agent isn't
// root the script runs as root through sudo. The password is only ever written
// to sudo's stdin.
func (r *Runner) RunScriptSudo(ctx context.Context, jobID, script, workdir string, extraEnv []string, sudoPassword string) Result {
	return r.run(ctx, jobID, script, workdir, append(BaseEnv(), extraEnv...), sudoPassword, nil, nil)
}

// RunScriptAs runs the script as another OS user, with exactly the environment
// given: nothing is inherited from the agent, whose own environment can hold
// secrets. Only a root agent can do this.
func (r *Runner) RunScriptAs(ctx context.Context, jobID, script, workdir string, env []string, cred *syscall.Credential) Result {
	return r.run(ctx, jobID, script, workdir, env, "", cred, nil)
}

// After runs once the script has exited successfully, inside the same job: what it emits goes to
// the same live log and log file, and an error from it fails the job. It is how a deploy that ran as
// the folder's owner (who can't restart services) restarts the service afterwards as the agent.
type After func(emit func(stream, text string)) error

// RunScriptThen is RunScriptAs with an optional cred (nil runs as the agent) and an After step.
// env is the complete environment of the script.
func (r *Runner) RunScriptThen(ctx context.Context, jobID, script, workdir string, env []string, cred *syscall.Credential, after After) Result {
	return r.run(ctx, jobID, script, workdir, env, "", cred, after)
}

func (r *Runner) run(ctx context.Context, jobID, script, workdir string, env []string, sudoPassword string, cred *syscall.Credential, after After) Result {
	logPath := filepath.Join(r.LogDir, fmt.Sprintf("%s.log", jobID))

	logFile, err := os.Create(logPath)
	if err != nil {
		return Result{JobID: jobID, Err: err}
	}
	defer logFile.Close()

	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Env = env
	if cred != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	}
	if sudoPassword != "" && !privileged.IsRoot() {
		sudoCmd, err := privileged.Command(ctx, privileged.Options{Password: sudoPassword}, nil, "bash", "-c", script)
		if err != nil {
			r.emit(jobID, "system", err.Error(), logFile)
			return Result{JobID: jobID, LogPath: logPath, Err: err}
		}
		cmd = sudoCmd
	}
	cmd.Dir = workdir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{JobID: jobID, LogPath: logPath, Err: err}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return Result{JobID: jobID, LogPath: logPath, Err: err}
	}

	if err := cmd.Start(); err != nil {
		r.emit(jobID, "system", fmt.Sprintf("failed to start: %v", err), logFile)
		return Result{JobID: jobID, LogPath: logPath, Err: err}
	}

	done := make(chan struct{}, 2)
	go r.pipe(jobID, "stdout", stdout, logFile, done)
	go r.pipe(jobID, "stderr", stderr, logFile, done)
	<-done
	<-done

	err = cmd.Wait()
	code := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}

	if after != nil && code == 0 {
		if aerr := after(func(stream, text string) { r.emit(jobID, stream, text, logFile) }); aerr != nil {
			code, err = 1, aerr
		}
	}

	r.Hub.Publish(wsstream.Line{JobID: jobID, Stream: "system", Done: true, Code: code, Text: fmt.Sprintf("exited with code %d", code)})
	fmt.Fprintf(logFile, "\n--- exited with code %d at %s ---\n", code, time.Now().UTC().Format(time.RFC3339))

	return Result{JobID: jobID, LogPath: logPath, Code: code, Err: err}
}

func (r *Runner) pipe(jobID, stream string, rc interface{ Read([]byte) (int, error) }, logFile *os.File, done chan struct{}) {
	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		text := scanner.Text()
		r.emit(jobID, stream, text, logFile)
	}
	done <- struct{}{}
}

func (r *Runner) emit(jobID, stream, text string, logFile *os.File) {
	r.Hub.Publish(wsstream.Line{JobID: jobID, Stream: stream, Text: text})
	fmt.Fprintf(logFile, "[%s] %s\n", stream, text)
}
