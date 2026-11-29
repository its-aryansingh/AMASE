package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/web"
)

type doctorStatus string

const (
	doctorOK   doctorStatus = "OK"
	doctorInfo doctorStatus = "INFO"
	doctorWarn doctorStatus = "WARN"
	doctorFail doctorStatus = "FAIL"

	doctorProbeTimeout  = 3 * time.Second
	doctorGHAuthTimeout = 8 * time.Second
)

var errStrayCheckUnsupported = errors.New("stray process check unsupported on this platform")

type doctorCheck struct {
	Name    string       `json:"name"`
	Status  doctorStatus `json:"status"`
	Summary string       `json:"summary"`
	Fix     string       `json:"fix,omitempty"`
}

type doctorSummary struct {
	OK   int `json:"ok"`
	Info int `json:"info"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
}

type doctorReport struct {
	CheckedAt time.Time     `json:"checked_at"`
	OS        string        `json:"os"`
	Arch      string        `json:"arch"`
	OK        bool          `json:"ok"`
	Checks    []doctorCheck `json:"checks"`
	Summary   doctorSummary `json:"summary"`
}

type doctorProcess struct {
	PID     int
	PPID    int
	Name    string
	CmdLine string
}

type doctorDeps struct {
	goos      string
	goarch    string
	cwd       string
	selfPID   int
	now       func() time.Time
	look      cliLookup
	run       cliRunner
	stateDir  func() (string, error)
	lock      func(string) (*os.File, error)
	webDist   func() (fs.FS, error)
	listProcs func(context.Context) ([]doctorProcess, error)
}

func defaultDoctorDeps() doctorDeps {
	cwd, _ := os.Getwd()
	return doctorDeps{
		goos:      runtime.GOOS,
		goarch:    runtime.GOARCH,
		cwd:       cwd,
		selfPID:   os.Getpid(),
		now:       func() time.Time { return time.Now().UTC() },
		look:      exec.LookPath,
		run:       runCLI,
		stateDir:  paths.StateDir,
		lock:      lockFile,
		webDist:   web.Dist,
		listProcs: listDoctorProcesses,
	}
}

func (d doctorDeps) withDefaults() doctorDeps {
	def := defaultDoctorDeps()
	if d.goos == "" {
		d.goos = def.goos
	}
	if d.goarch == "" {
		d.goarch = def.goarch
	}
	if d.selfPID == 0 {
		d.selfPID = def.selfPID
	}
	if d.now == nil {
		d.now = def.now
	}
	if d.look == nil {
		d.look = def.look
	}
	if d.run == nil {
		d.run = def.run
	}
	if d.stateDir == nil {
		d.stateDir = def.stateDir
	}
	if d.lock == nil {
		d.lock = def.lock
	}
	if d.webDist == nil {
		d.webDist = def.webDist
	}
	if d.listProcs == nil {
		d.listProcs = def.listProcs
	}
	return d
}

func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	return doctorWithDeps(args, stdout, stderr, defaultDoctorDeps())
}

func doctorWithDeps(args []string, stdout, stderr io.Writer, deps doctorDeps) int {
	asJSON, err := parseDoctor(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "amase doctor: %v\n", err)
		return exitUsage
	}

	report := runDoctor(context.Background(), deps)
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(report)
	} else {
		err = writeDoctorTable(stdout, report)
	}
	if err != nil {
		fmt.Fprintf(stderr, "amase doctor: %v\n", err)
		return exitUsage
	}
	if !report.OK {
		return exitCheck
	}
	return exitOK
}

func parseDoctor(args []string, help io.Writer) (bool, error) {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "emit the environment report as JSON")
	fs.Usage = func() {
		fmt.Fprintln(help, "usage: amase doctor [--json]")
		fs.SetOutput(help)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return false, err
	}
	if fs.NArg() != 0 {
		return false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return *asJSON, nil
}

func runDoctor(ctx context.Context, deps doctorDeps) doctorReport {
	deps = deps.withDefaults()
	report := doctorReport{
		CheckedAt: deps.now(),
		OS:        deps.goos,
		Arch:      deps.goarch,
	}
	add := func(c doctorCheck) {
		c.Summary = runLine(c.Summary)
		c.Fix = runLine(c.Fix)
		report.Checks = append(report.Checks, c)
		switch c.Status {
		case doctorOK:
			report.Summary.OK++
		case doctorInfo:
			report.Summary.Info++
		case doctorWarn:
			report.Summary.Warn++
		case doctorFail:
			report.Summary.Fail++
		}
	}

	add(checkGit(ctx, deps))
	stateDir, stateCheck := checkStateDir(deps)
	add(stateCheck)
	add(checkStateLock(stateDir, stateCheck.Status == doctorOK, deps.lock))
	add(checkHarnessCLI(ctx, "claude", "Install Claude Code and sign in to enable Claude tasks", deps))
	add(checkHarnessCLI(ctx, "codex", "Install Codex CLI and sign in to enable Codex tasks", deps))
	add(checkGH(ctx, deps))
	if nodeCheck, ok := checkNodeIfUIPresent(ctx, deps); ok {
		add(nodeCheck)
	}
	add(checkEmbeddedUI(deps))
	if winCheck, ok := checkWindowsPowerShell(deps.goos); ok {
		add(winCheck)
	}
	add(checkStrayProcesses(ctx, deps))

	report.OK = report.Summary.Fail == 0
	return report
}

func checkGit(ctx context.Context, deps doctorDeps) doctorCheck {
	version, err := probeCLIVersion(ctx, "git", deps.look, deps.run)
	if err != nil {
		return doctorCheck{
			Name:    "git",
			Status:  doctorFail,
			Summary: err.Error(),
			Fix:     "Install Git and ensure git is on PATH",
		}
	}
	return doctorCheck{Name: "git", Status: doctorOK, Summary: version}
}

func checkStateDir(deps doctorDeps) (string, doctorCheck) {
	dir, err := deps.stateDir()
	if err != nil {
		return "", doctorCheck{
			Name:    "state_dir",
			Status:  doctorFail,
			Summary: fmt.Sprintf("cannot resolve state directory: %v", err),
			Fix:     "Set AMASE_HOME to a writable directory outside synced folders",
		}
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", doctorCheck{
			Name:    "state_dir",
			Status:  doctorFail,
			Summary: fmt.Sprintf("cannot resolve state path: %v", err),
			Fix:     "Set AMASE_HOME to a valid local directory",
		}
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return "", doctorCheck{
			Name:    "state_dir",
			Status:  doctorFail,
			Summary: fmt.Sprintf("cannot create %s: %v", absDir, err),
			Fix:     "Check parent permissions or set AMASE_HOME to a writable directory",
		}
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return "", doctorCheck{
			Name:    "state_dir",
			Status:  doctorFail,
			Summary: fmt.Sprintf("state path %s is not a directory", absDir),
			Fix:     "Point AMASE_HOME at a writable directory",
		}
	}
	probe, err := os.CreateTemp(absDir, ".amase-doctor-*")
	if err != nil {
		return "", doctorCheck{
			Name:    "state_dir",
			Status:  doctorFail,
			Summary: fmt.Sprintf("%s is not writable: %v", absDir, err),
			Fix:     "Grant write permissions on the state directory or change AMASE_HOME",
		}
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return absDir, doctorCheck{
		Name:    "state_dir",
		Status:  doctorOK,
		Summary: fmt.Sprintf("%s (writable)", absDir),
	}
}

func checkStateLock(dir string, stateOK bool, lock func(string) (*os.File, error)) doctorCheck {
	if !stateOK || dir == "" {
		return doctorCheck{
			Name:    "state_lock",
			Status:  doctorInfo,
			Summary: "skipped because state directory is unavailable",
			Fix:     "Fix the state_dir check first",
		}
	}
	lockPath := filepath.Join(dir, "daemon.lock")
	f, err := lock(lockPath)
	if err == nil {
		_ = f.Close()
		return doctorCheck{
			Name:    "state_lock",
			Status:  doctorOK,
			Summary: "state lock is free",
		}
	}
	if errors.Is(err, errStateLocked) {
		return doctorCheck{
			Name:    "state_lock",
			Status:  doctorWarn,
			Summary: "amase serve is running",
			Fix:     "Stop the running daemon or set AMASE_HOME to a separate directory",
		}
	}
	return doctorCheck{
		Name:    "state_lock",
		Status:  doctorWarn,
		Summary: fmt.Sprintf("could not probe state lock: %v", err),
		Fix:     "Check permissions on daemon.lock in the state directory",
	}
}

func checkHarnessCLI(ctx context.Context, name, fix string, deps doctorDeps) doctorCheck {
	version, reason := probeHarnessVersion(ctx, name, name, name, deps.look, deps.run)
	if reason != "" {
		return doctorCheck{
			Name:    name,
			Status:  doctorWarn,
			Summary: reason,
			Fix:     fix,
		}
	}
	return doctorCheck{Name: name, Status: doctorOK, Summary: version}
}

func checkGH(ctx context.Context, deps doctorDeps) doctorCheck {
	path, err := deps.look("gh")
	if err != nil {
		return doctorCheck{
			Name:    "gh",
			Status:  doctorWarn,
			Summary: "gh not found on PATH (issue import unavailable)",
			Fix:     "Install GitHub CLI (gh) and run `gh auth login`",
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, doctorGHAuthTimeout)
	defer cancel()
	// Never echo stdout/stderr from `gh auth status` so account or token details never leak.
	if _, _, err := deps.run(runCtx, path, "auth", "status"); err != nil {
		msg := "gh is not authenticated (issue import unavailable)"
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			msg = "gh auth status timed out (issue import unavailable)"
		}
		return doctorCheck{
			Name:    "gh",
			Status:  doctorWarn,
			Summary: msg,
			Fix:     "Run `gh auth login` to enable GitHub issue import",
		}
	}
	return doctorCheck{
		Name:    "gh",
		Status:  doctorOK,
		Summary: "gh installed and authenticated",
	}
}

func checkNodeIfUIPresent(ctx context.Context, deps doctorDeps) (doctorCheck, bool) {
	if !hasUISource(deps.cwd) {
		return doctorCheck{}, false
	}
	version, err := probeCLIVersion(ctx, "node", deps.look, deps.run)
	if err != nil {
		return doctorCheck{
			Name:    "node",
			Status:  doctorInfo,
			Summary: "ui/ source present; node unavailable (" + err.Error() + ")",
			Fix:     "Install Node.js to rebuild ui/ into amase/web/dist",
		}, true
	}
	return doctorCheck{
		Name:    "node",
		Status:  doctorInfo,
		Summary: fmt.Sprintf("%s (ui/ source present)", version),
	}, true
}

func checkEmbeddedUI(deps doctorDeps) doctorCheck {
	dist, err := deps.webDist()
	if err == nil {
		info, statErr := fs.Stat(dist, "index.html")
		if statErr == nil && !info.IsDir() {
			return doctorCheck{
				Name:    "embedded_ui",
				Status:  doctorOK,
				Summary: "embedded UI index.html present",
			}
		}
	}
	return doctorCheck{
		Name:    "embedded_ui",
		Status:  doctorWarn,
		Summary: "embedded UI index.html missing (dev build without UI)",
		Fix:     "Run `npm --prefix ui run build` before building amase",
	}
}

func checkWindowsPowerShell(goos string) (doctorCheck, bool) {
	if goos != "windows" {
		return doctorCheck{}, false
	}
	return doctorCheck{
		Name:    "windows_shell",
		Status:  doctorInfo,
		Summary: "agents run shell commands through PowerShell on Windows, which escalates",
		Fix:     "Toolgate parses POSIX bash only; expect approval prompts on PowerShell commands",
	}, true
}

func checkStrayProcesses(ctx context.Context, deps doctorDeps) doctorCheck {
	procs, err := deps.listProcs(ctx)
	if errors.Is(err, errStrayCheckUnsupported) {
		return doctorCheck{
			Name:    "stray_processes",
			Status:  doctorInfo,
			Summary: fmt.Sprintf("skipped on %s", deps.goos),
		}
	}
	if err != nil {
		return doctorCheck{
			Name:    "stray_processes",
			Status:  doctorInfo,
			Summary: fmt.Sprintf("skipped (%v)", err),
		}
	}
	strays := findStrayProcesses(procs, deps.selfPID, deps.goos)
	if len(strays) == 0 {
		return doctorCheck{
			Name:    "stray_processes",
			Status:  doctorOK,
			Summary: "no stray claude/codex processes",
		}
	}
	items := make([]string, 0, len(strays))
	for _, p := range strays {
		items = append(items, fmt.Sprintf("%s (PID %d)", p.Name, p.PID))
	}
	return doctorCheck{
		Name:    "stray_processes",
		Status:  doctorWarn,
		Summary: fmt.Sprintf("%d stray process(es): %s", len(strays), strings.Join(items, ", ")),
		Fix:     "Inspect and terminate orphaned claude/codex PIDs if no longer needed",
	}
}

func probeCLIVersion(ctx context.Context, name string, look cliLookup, run cliRunner) (string, error) {
	path, err := look(name)
	if err != nil {
		return "", fmt.Errorf("%s not found on PATH", name)
	}
	runCtx, cancel := context.WithTimeout(ctx, doctorProbeTimeout)
	defer cancel()
	stdout, stderr, err := run(runCtx, path, "--version")
	version := firstCLILine(stdout, 200)
	if version == "" {
		version = firstCLILine(stderr, 200)
	}
	if err != nil || version == "" {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%s --version timed out", name)
		}
		return "", fmt.Errorf("%s --version failed", name)
	}
	return version, nil
}

func hasUISource(cwd string) bool {
	if cwd == "" {
		return false
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return false
	}
	for {
		if regularCLIFile(filepath.Join(dir, "ui", "package.json")) {
			return true
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func findStrayProcesses(procs []doctorProcess, selfPID int, goos string) []doctorProcess {
	alive := make(map[int]bool, len(procs))
	for _, p := range procs {
		if p.PID > 0 {
			alive[p.PID] = true
		}
	}
	var strays []doctorProcess
	for _, p := range procs {
		if p.PID <= 0 || p.PID == selfPID {
			continue
		}
		if !isAgentProcess(p.Name, p.CmdLine) {
			continue
		}
		// On Linux, the kernel reparents orphaned processes to PID 1.
		parentDead := p.PPID > 0 && !alive[p.PPID]
		if goos == "linux" && p.PPID == 1 && p.PID != 1 {
			parentDead = true
		}
		if parentDead {
			strays = append(strays, p)
		}
	}
	return strays
}

func isAgentProcess(name, cmdline string) bool {
	base := exeBase(name)
	if base == "claude" || base == "codex" {
		return true
	}
	if base == "node" || base == "nodejs" {
		for _, arg := range strings.Fields(cmdline) {
			argBase := exeBase(arg)
			if argBase == "claude" || argBase == "codex" || argBase == "codex.js" ||
				strings.HasSuffix(strings.ToLower(strings.ReplaceAll(arg, `\`, "/")), "/@anthropic-ai/claude-code/cli.js") {
				return true
			}
		}
	}
	return false
}

func exeBase(path string) string {
	if idx := strings.LastIndexAny(path, `/\`); idx >= 0 {
		path = path[idx+1:]
	}
	return strings.ToLower(strings.TrimSuffix(path, ".exe"))
}

func parseProcDir(procRoot string) ([]doctorProcess, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	var procs []doctorProcess
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		statBytes, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		comm, ppid, ok := parseProcStat(string(statBytes))
		if !ok {
			continue
		}
		cmdBytes, _ := os.ReadFile(filepath.Join(procRoot, entry.Name(), "cmdline"))
		args := splitProcCmdline(cmdBytes)
		name := comm
		if len(args) > 0 && args[0] != "" {
			name = args[0]
		}
		procs = append(procs, doctorProcess{
			PID:     pid,
			PPID:    ppid,
			Name:    name,
			CmdLine: strings.Join(args, " "),
		})
	}
	return procs, nil
}

func parseProcStat(stat string) (comm string, ppid int, ok bool) {
	open := strings.IndexByte(stat, '(')
	close := strings.LastIndexByte(stat, ')')
	if open < 0 || close <= open {
		return "", 0, false
	}
	comm = stat[open+1 : close]
	fields := strings.Fields(stat[close+1:])
	if len(fields) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, false
	}
	return comm, ppid, true
}

func splitProcCmdline(raw []byte) []string {
	var args []string
	for _, part := range bytes.Split(raw, []byte{0}) {
		if len(part) > 0 {
			args = append(args, string(part))
		}
	}
	return args
}

func writeDoctorTable(w io.Writer, r doctorReport) error {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tCHECK\tDETAIL\tFIX")
	for _, c := range r.Checks {
		fix := runLine(c.Fix)
		if fix == "" {
			fix = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", c.Status, c.Name, runLine(c.Summary), fix)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(&buf, "\nSummary: %d ok, %d info, %d warn, %d fail\n",
		r.Summary.OK, r.Summary.Info, r.Summary.Warn, r.Summary.Fail)
	_, err := w.Write(buf.Bytes())
	return err
}
