package updater

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/billyham07/harness-observer/internal/buildinfo"
	"github.com/billyham07/harness-observer/internal/logx"
)

const (
	DefaultRepo        = "billyham07/harness-observer"
	DefaultAPIBase     = "https://api.github.com"
	DefaultCheckTTL    = 6 * time.Hour
	EnvDisableCheck    = "HARNESS_OBSERVER_NO_UPDATE_CHECK"
	maxReleaseJSONSize = 2 << 20   // 2 MiB
	maxArchiveBytes    = 256 << 20 // 256 MiB
	maxExtractFileSize = 256 << 20 // 256 MiB
)

type State string

const (
	StateIdle        State = "idle"
	StateChecking    State = "checking"
	StateDownloading State = "downloading"
	StateVerifying   State = "verifying"
	StateInstalling  State = "installing"
	StateRestarting  State = "restarting"
	StateDone        State = "done"
	StateError       State = "error"
)

// ReleaseInfo describes the latest published GitHub Release and the matching
// archive asset for the current OS/architecture (if one was published).
type ReleaseInfo struct {
	TagName     string     `json:"tag_name"`
	Name        string     `json:"name,omitempty"`
	Body        string     `json:"body,omitempty"`
	HTMLURL     string     `json:"html_url,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	AssetName   string     `json:"asset_name,omitempty"`
	AssetURL    string     `json:"asset_url,omitempty"`
	AssetSize   int64      `json:"asset_size,omitempty"`
	AssetDigest string     `json:"asset_digest,omitempty"`
}

// Status is the JSON snapshot served by /api/update and returned by Check/Apply.
type Status struct {
	CurrentVersion   string       `json:"current_version"`
	Platform         string       `json:"platform"`
	Repo             string       `json:"repo"`
	State            State        `json:"state"`
	UpdateAvailable  bool         `json:"update_available"`
	IsDevBuild       bool         `json:"is_dev_build"`
	CanSelfUpdate    bool         `json:"can_self_update"`
	SelfUpdateReason string       `json:"self_update_reason,omitempty"`
	CheckedAt        *time.Time   `json:"checked_at,omitempty"`
	Latest           *ReleaseInfo `json:"latest,omitempty"`
	DownloadedBytes  int64        `json:"downloaded_bytes,omitempty"`
	TotalBytes       int64        `json:"total_bytes,omitempty"`
	TargetVersion    string       `json:"target_version,omitempty"`
	Error            string       `json:"error,omitempty"`
}

type Options struct {
	Repo              string
	APIBase           string
	CurrentVersion    string
	GOOS              string
	GOARCH            string
	ExePath           string
	HTTPClient        *http.Client
	CheckTTL          time.Duration
	AllowInsecureHost bool
	SkipSmokeTest     bool
	OnRestart         func()
	RestartDelay      time.Duration
}

// Manager coordinates release checks and single-flight in-place upgrades.
type Manager struct {
	opts Options
	log  *logx.Logger

	mu     sync.RWMutex
	status Status
	busy   bool
}

func NewManager(opts Options) *Manager {
	if strings.TrimSpace(opts.Repo) == "" {
		opts.Repo = DefaultRepo
	}
	if strings.TrimSpace(opts.APIBase) == "" {
		opts.APIBase = DefaultAPIBase
	}
	opts.APIBase = strings.TrimRight(opts.APIBase, "/")
	if strings.TrimSpace(opts.CurrentVersion) == "" {
		opts.CurrentVersion = buildinfo.Version()
	}
	if strings.TrimSpace(opts.GOOS) == "" {
		opts.GOOS = runtime.GOOS
	}
	if strings.TrimSpace(opts.GOARCH) == "" {
		opts.GOARCH = runtime.GOARCH
	}
	if strings.TrimSpace(opts.ExePath) == "" {
		if p, err := os.Executable(); err == nil {
			if resolved, rErr := filepath.EvalSymlinks(p); rErr == nil {
				p = resolved
			}
			opts.ExePath = p
		}
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 5 * time.Minute}
	}
	if opts.CheckTTL == 0 {
		opts.CheckTTL = DefaultCheckTTL
	}
	if opts.RestartDelay == 0 {
		opts.RestartDelay = 400 * time.Millisecond
	}

	canSelf, reason := detectSelfUpdateSupport(opts.ExePath, opts.GOOS)
	return &Manager{
		opts: opts,
		log:  logx.New("updater"),
		status: Status{
			CurrentVersion:   opts.CurrentVersion,
			Platform:         opts.GOOS + "-" + opts.GOARCH,
			Repo:             opts.Repo,
			State:            StateIdle,
			IsDevBuild:       IsDevVersion(opts.CurrentVersion),
			CanSelfUpdate:    canSelf,
			SelfUpdateReason: reason,
		},
	}
}

func detectSelfUpdateSupport(exePath, goos string) (bool, string) {
	if strings.TrimSpace(exePath) == "" {
		return false, "could not locate current executable path"
	}
	if goos != "windows" && goos != "linux" && goos != "darwin" {
		return false, fmt.Sprintf("self-update is not supported on %s", goos)
	}
	// Running via `go run` executes a temporary binary inside os.TempDir()/go-build...
	cleanExe := filepath.Clean(exePath)
	cleanTmp := filepath.Clean(os.TempDir())
	if strings.HasPrefix(strings.ToLower(cleanExe), strings.ToLower(cleanTmp)) &&
		strings.Contains(strings.ToLower(cleanExe), "go-build") {
		return false, "running via go run; build or install a release binary to self-update"
	}
	return true, ""
}

// Status returns a deep copy of the current updater state.
func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneStatus(m.status)
}

func cloneStatus(s Status) Status {
	if s.CheckedAt != nil {
		t := *s.CheckedAt
		s.CheckedAt = &t
	}
	if s.Latest != nil {
		cp := *s.Latest
		if cp.PublishedAt != nil {
			t := *cp.PublishedAt
			cp.PublishedAt = &t
		}
		s.Latest = &cp
	}
	return s
}

// MaybeCheck runs a single non-blocking best-effort release check in the
// background unless disabled or checked within CheckTTL.
func (m *Manager) MaybeCheck(ctx context.Context) {
	if checkDisabledByEnv() || m.opts.CheckTTL < 0 {
		return
	}
	m.mu.RLock()
	busy := m.busy
	checkedAt := m.status.CheckedAt
	m.mu.RUnlock()
	if busy {
		return
	}
	if checkedAt != nil && time.Since(*checkedAt) < m.opts.CheckTTL {
		return
	}
	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := m.Check(checkCtx); err != nil && !errors.Is(err, context.Canceled) {
			m.log.Debug("background update check failed", "err", err)
		}
	}()
}

func checkDisabledByEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvDisableCheck)))
	return v == "1" || v == "true" || v == "yes"
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// Check queries GitHub Releases for the latest release and updates Status.
func (m *Manager) Check(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.busy {
		st := cloneStatus(m.status)
		m.mu.Unlock()
		return st, fmt.Errorf("update operation already in progress (%s)", st.State)
	}
	m.busy = true
	m.status.State = StateChecking
	m.status.Error = ""
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.busy = false
		if m.status.State == StateChecking {
			m.status.State = StateIdle
		}
		m.mu.Unlock()
	}()

	rel, err := m.fetchLatestRelease(ctx)
	now := time.Now().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.CheckedAt = &now
	if err != nil {
		m.status.State = StateError
		m.status.Error = err.Error()
		return cloneStatus(m.status), err
	}

	m.status.Latest = &rel
	m.status.Error = ""
	m.status.State = StateIdle
	m.status.UpdateAvailable = isUpdateAvailable(m.status.CurrentVersion, rel.TagName)
	return cloneStatus(m.status), nil
}

func isUpdateAvailable(current, latest string) bool {
	if IsDevVersion(current) {
		return false
	}
	cmp, ok := CompareVersions(current, latest)
	return ok && cmp < 0
}

func (m *Manager) fetchLatestRelease(ctx context.Context) (ReleaseInfo, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", m.opts.APIBase, m.opts.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "harness-observer/"+m.opts.CurrentVersion)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	client := m.opts.HTTPClient
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("check github release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			return ReleaseInfo{}, fmt.Errorf("github release api returned %s: %s", resp.Status, msg)
		}
		return ReleaseInfo{}, fmt.Errorf("github release api returned %s", resp.Status)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseJSONSize))
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("read release metadata: %w", err)
	}
	var gh githubRelease
	if err := json.Unmarshal(raw, &gh); err != nil {
		return ReleaseInfo{}, fmt.Errorf("decode release metadata: %w", err)
	}
	if strings.TrimSpace(gh.TagName) == "" {
		return ReleaseInfo{}, errors.New("github release metadata missing tag_name")
	}

	info := ReleaseInfo{
		TagName: strings.TrimSpace(gh.TagName),
		Name:    strings.TrimSpace(gh.Name),
		Body:    strings.TrimSpace(gh.Body),
		HTMLURL: strings.TrimSpace(gh.HTMLURL),
	}
	if gh.PublishedAt != "" {
		if t, err := time.Parse(time.RFC3339, gh.PublishedAt); err == nil {
			u := t.UTC()
			info.PublishedAt = &u
		}
	}
	if asset, ok := matchPlatformAsset(gh.Assets, info.TagName, m.opts.GOOS, m.opts.GOARCH); ok {
		info.AssetName = asset.Name
		info.AssetURL = asset.BrowserDownloadURL
		info.AssetSize = asset.Size
		info.AssetDigest = strings.TrimSpace(asset.Digest)
	}
	return info, nil
}

func matchPlatformAsset(assets []githubAsset, tag, goos, goarch string) (githubAsset, bool) {
	exact := fmt.Sprintf("harness-observer_%s_%s-%s.zip", tag, goos, goarch)
	suffix := fmt.Sprintf("_%s-%s.zip", goos, goarch)
	for _, a := range assets {
		if strings.EqualFold(a.Name, exact) && a.BrowserDownloadURL != "" {
			return a, true
		}
	}
	for _, a := range assets {
		if strings.HasSuffix(strings.ToLower(a.Name), strings.ToLower(suffix)) && a.BrowserDownloadURL != "" {
			return a, true
		}
	}
	return githubAsset{}, false
}

// StartApply validates preconditions and begins downloading and installing the
// latest release asynchronously. The caller polls Status() (or GET /api/update)
// for progress and completion.
func (m *Manager) StartApply(ctx context.Context, force bool) (Status, error) {
	// Ensure we have fresh release metadata if not checked yet.
	if m.Status().Latest == nil {
		if _, err := m.Check(ctx); err != nil {
			return m.Status(), err
		}
	}

	m.mu.Lock()
	if m.busy {
		st := cloneStatus(m.status)
		m.mu.Unlock()
		return st, fmt.Errorf("update operation already in progress (%s)", st.State)
	}
	rel, err := m.validateApplyLocked(force)
	if err != nil {
		m.status.Error = err.Error()
		st := cloneStatus(m.status)
		m.mu.Unlock()
		return st, err
	}
	m.busy = true
	m.status.State = StateDownloading
	m.status.Error = ""
	m.status.DownloadedBytes = 0
	m.status.TotalBytes = rel.AssetSize
	m.status.TargetVersion = rel.TagName
	st := cloneStatus(m.status)
	m.mu.Unlock()

	go func() {
		applyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_ = m.executeApply(applyCtx, rel)
	}()
	return st, nil
}

// Apply synchronously checks (if needed), downloads, verifies, and installs the
// latest release. Used by the CLI `harness-observer update` command.
func (m *Manager) Apply(ctx context.Context, force bool) (Status, error) {
	if m.Status().Latest == nil {
		if _, err := m.Check(ctx); err != nil {
			return m.Status(), err
		}
	}

	m.mu.Lock()
	if m.busy {
		st := cloneStatus(m.status)
		m.mu.Unlock()
		return st, fmt.Errorf("update operation already in progress (%s)", st.State)
	}
	rel, err := m.validateApplyLocked(force)
	if err != nil {
		m.status.Error = err.Error()
		st := cloneStatus(m.status)
		m.mu.Unlock()
		return st, err
	}
	m.busy = true
	m.status.State = StateDownloading
	m.status.Error = ""
	m.status.DownloadedBytes = 0
	m.status.TotalBytes = rel.AssetSize
	m.status.TargetVersion = rel.TagName
	m.mu.Unlock()

	err = m.executeApply(ctx, rel)
	return m.Status(), err
}

func (m *Manager) validateApplyLocked(force bool) (ReleaseInfo, error) {
	if !m.status.CanSelfUpdate {
		reason := m.status.SelfUpdateReason
		if reason == "" {
			reason = "self-update is unavailable in this environment"
		}
		return ReleaseInfo{}, errors.New(reason)
	}
	if m.status.Latest == nil {
		return ReleaseInfo{}, errors.New("no release metadata loaded; run check first")
	}
	rel := *m.status.Latest
	if rel.AssetURL == "" {
		return ReleaseInfo{}, fmt.Errorf("release %s does not include a prebuilt archive for %s", rel.TagName, m.status.Platform)
	}
	if !force {
		if m.status.IsDevBuild {
			return ReleaseInfo{}, fmt.Errorf("running development build %s (pass force to install %s)", m.status.CurrentVersion, rel.TagName)
		}
		if !m.status.UpdateAvailable {
			return ReleaseInfo{}, fmt.Errorf("already up to date (%s)", m.status.CurrentVersion)
		}
	}
	if err := m.validateDownloadURL(rel.AssetURL); err != nil {
		return ReleaseInfo{}, err
	}
	return rel, nil
}

func (m *Manager) validateDownloadURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid asset url: %w", err)
	}
	if m.opts.AllowInsecureHost {
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("unsupported asset url scheme %q", u.Scheme)
		}
		return nil
	}
	if u.Scheme != "https" {
		return fmt.Errorf("refusing non-https asset url %q", rawURL)
	}
	host := strings.ToLower(u.Hostname())
	allowed := host == "github.com" ||
		strings.HasSuffix(host, ".github.com") ||
		strings.HasSuffix(host, ".githubusercontent.com")
	if !allowed {
		return fmt.Errorf("refusing asset download from untrusted host %q", host)
	}
	return nil
}

func (m *Manager) executeApply(ctx context.Context, rel ReleaseInfo) error {
	fail := func(err error) error {
		m.mu.Lock()
		m.status.State = StateError
		m.status.Error = err.Error()
		m.busy = false
		m.mu.Unlock()
		return err
	}

	installDir := filepath.Dir(m.opts.ExePath)
	stageDir, err := os.MkdirTemp(installDir, ".harness-observer-update-*")
	if err != nil {
		return fail(fmt.Errorf("install directory %s is not writable: %w", installDir, err))
	}
	defer os.RemoveAll(stageDir)

	zipPath := filepath.Join(stageDir, "release.zip")
	digestHex, err := m.downloadAsset(ctx, rel.AssetURL, zipPath)
	if err != nil {
		return fail(err)
	}

	m.setState(StateVerifying)
	if expected := parseSHA256Digest(rel.AssetDigest); expected != "" {
		if !strings.EqualFold(digestHex, expected) {
			return fail(fmt.Errorf("sha256 mismatch for %s: got %s, want %s", rel.AssetName, digestHex, expected))
		}
	}

	staged, err := m.extractReleaseZip(zipPath, stageDir)
	if err != nil {
		return fail(err)
	}

	if !m.opts.SkipSmokeTest {
		if err := m.smokeTestBinary(ctx, staged.binaryPath, stageDir, rel.TagName); err != nil {
			return fail(err)
		}
	}

	m.setState(StateInstalling)
	if err := m.installStagedFiles(installDir, staged); err != nil {
		return fail(err)
	}

	m.mu.Lock()
	m.status.UpdateAvailable = false
	m.status.Error = ""
	if m.opts.OnRestart != nil {
		m.status.State = StateRestarting
	} else {
		m.status.State = StateDone
		m.status.CurrentVersion = rel.TagName
	}
	onRestart := m.opts.OnRestart
	delay := m.opts.RestartDelay
	m.busy = false
	m.mu.Unlock()

	if onRestart != nil {
		go func() {
			time.Sleep(delay)
			onRestart()
		}()
	}
	return nil
}

func (m *Manager) setState(st State) {
	m.mu.Lock()
	m.status.State = st
	m.mu.Unlock()
}

func (m *Manager) downloadAsset(ctx context.Context, assetURL, dstPath string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "harness-observer/"+m.opts.CurrentVersion)

	resp, err := m.opts.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download release archive: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download release archive: server returned %s", resp.Status)
	}
	if resp.ContentLength > maxArchiveBytes {
		return "", fmt.Errorf("release archive too large (%d bytes)", resp.ContentLength)
	}
	if resp.ContentLength > 0 {
		m.mu.Lock()
		m.status.TotalBytes = resp.ContentLength
		m.mu.Unlock()
	}

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("create temp archive: %w", err)
	}
	defer out.Close()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxArchiveBytes+1)
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxArchiveBytes {
				return "", fmt.Errorf("release archive exceeded max size (%d bytes)", maxArchiveBytes)
			}
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				return "", fmt.Errorf("write temp archive: %w", wErr)
			}
			_, _ = hasher.Write(buf[:n])
			m.mu.Lock()
			m.status.DownloadedBytes = written
			m.mu.Unlock()
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return "", fmt.Errorf("read release archive: %w", rErr)
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func parseSHA256Digest(digest string) string {
	s := strings.TrimSpace(digest)
	if strings.HasPrefix(strings.ToLower(s), "sha256:") {
		h := strings.TrimSpace(s[7:])
		if len(h) == 64 {
			return strings.ToLower(h)
		}
	}
	return ""
}

type stagedFiles struct {
	binaryPath  string
	runtimeName string
	runtimePath string
	readmePath  string
}

func expectedFilesForOS(goos string) (binaryName, runtimeName string) {
	switch goos {
	case "windows":
		return "harness-observer.exe", "duckdb.dll"
	case "darwin":
		return "harness-observer", "libduckdb.dylib"
	default:
		return "harness-observer", "libduckdb.so"
	}
}

func (m *Manager) extractReleaseZip(zipPath, stageDir string) (stagedFiles, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return stagedFiles{}, fmt.Errorf("open release archive: %w", err)
	}
	defer zr.Close()

	wantBin, wantRuntime := expectedFilesForOS(m.opts.GOOS)
	var out stagedFiles

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// Reject symlinks or path traversal segments inside the archive.
		if f.Mode()&os.ModeSymlink != 0 {
			return stagedFiles{}, fmt.Errorf("refusing symlink %q in release archive", f.Name)
		}
		cleanName := filepath.ToSlash(filepath.Clean(f.Name))
		if strings.HasPrefix(cleanName, "/") || strings.HasPrefix(cleanName, "../") || strings.Contains(cleanName, "/../") {
			return stagedFiles{}, fmt.Errorf("unsafe path %q in release archive", f.Name)
		}
		base := filepath.Base(cleanName)
		var dst string
		var mode os.FileMode = 0o644
		switch {
		case strings.EqualFold(base, wantBin):
			dst = filepath.Join(stageDir, wantBin)
			mode = 0o755
			out.binaryPath = dst
		case strings.EqualFold(base, wantRuntime):
			dst = filepath.Join(stageDir, wantRuntime)
			mode = 0o755
			out.runtimeName = wantRuntime
			out.runtimePath = dst
		case strings.EqualFold(base, "README.txt"):
			dst = filepath.Join(stageDir, "README.txt")
			out.readmePath = dst
		default:
			continue
		}
		if err := extractZipEntry(f, dst, mode); err != nil {
			return stagedFiles{}, err
		}
	}

	if out.binaryPath == "" {
		return stagedFiles{}, fmt.Errorf("release archive is missing %s", wantBin)
	}
	return out, nil
}

func extractZipEntry(f *zip.File, dst string, mode os.FileMode) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("read %s from archive: %w", f.Name, err)
	}
	defer rc.Close()

	w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	defer w.Close()

	n, err := io.Copy(w, io.LimitReader(rc, maxExtractFileSize+1))
	if err != nil {
		return fmt.Errorf("extract %s: %w", f.Name, err)
	}
	if n > maxExtractFileSize {
		return fmt.Errorf("extracted file %s exceeded size limit", f.Name)
	}
	return w.Close()
}

func (m *Manager) smokeTestBinary(ctx context.Context, binPath, stageDir, expectedTag string) error {
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(testCtx, binPath, "version")
	cmd.Dir = stageDir
	env := os.Environ()
	switch m.opts.GOOS {
	case "linux":
		env = append(env, "LD_LIBRARY_PATH="+stageDir)
	case "darwin":
		env = append(env, "DYLD_LIBRARY_PATH="+stageDir)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("staged binary smoke-test failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	reported := strings.TrimSpace(string(out))
	prefix := "harness-observer " + expectedTag
	if !strings.HasPrefix(reported, prefix) {
		return fmt.Errorf("staged binary reported %q, expected prefix %q", reported, prefix)
	}
	return nil
}

func (m *Manager) installStagedFiles(installDir string, staged stagedFiles) error {
	var runtimeReplaced bool
	var runtimeDst, runtimeOld string

	if staged.runtimePath != "" && staged.runtimeName != "" {
		runtimeDst = filepath.Join(installDir, staged.runtimeName)
		same, _ := filesHaveSameSHA256(staged.runtimePath, runtimeDst)
		if !same {
			oldPath, err := replaceFile(staged.runtimePath, runtimeDst, m.opts.GOOS)
			if err != nil {
				return fmt.Errorf("install %s: %w", staged.runtimeName, err)
			}
			runtimeReplaced = true
			runtimeOld = oldPath
		}
	}

	if _, err := replaceFile(staged.binaryPath, m.opts.ExePath, m.opts.GOOS); err != nil {
		// Roll back runtime library swap if we changed it before failing on binary.
		if runtimeReplaced && runtimeOld != "" {
			_ = os.Remove(runtimeDst)
			_ = os.Rename(runtimeOld, runtimeDst)
		}
		return fmt.Errorf("install binary: %w", err)
	}

	if staged.readmePath != "" {
		readmeDst := filepath.Join(installDir, "README.txt")
		_, _ = replaceFile(staged.readmePath, readmeDst, m.opts.GOOS)
	}
	return nil
}

// replaceFile moves src into dst safely. On Windows, running executables and
// loaded DLLs cannot be overwritten or deleted in place, but can be renamed
// aside to dst+".old" before moving the replacement into place.
func replaceFile(src, dst, goos string) (backupPath string, err error) {
	if goos == "windows" {
		if _, statErr := os.Stat(dst); statErr == nil {
			old := dst + ".old"
			_ = os.Remove(old)
			if err := os.Rename(dst, old); err != nil {
				return "", fmt.Errorf("move current %s aside: %w", filepath.Base(dst), err)
			}
			if err := os.Rename(src, dst); err != nil {
				_ = os.Rename(old, dst)
				return "", fmt.Errorf("move new %s into place: %w", filepath.Base(dst), err)
			}
			return old, nil
		}
		if err := os.Rename(src, dst); err != nil {
			return "", err
		}
		return "", nil
	}

	// Unix allows atomic rename directly over a running binary or mapped .so/.dylib.
	if err := os.Rename(src, dst); err != nil {
		return "", err
	}
	return "", nil
}

func filesHaveSameSHA256(a, b string) (bool, error) {
	ha, err := fileSHA256(a)
	if err != nil {
		return false, err
	}
	hb, err := fileSHA256(b)
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func cleanupOldFilesFor(exePath string) []string {
	dir := filepath.Dir(exePath)
	candidates := []string{
		exePath + ".old",
		filepath.Join(dir, "duckdb.dll.old"),
		filepath.Join(dir, "libduckdb.so.old"),
		filepath.Join(dir, "libduckdb.dylib.old"),
		filepath.Join(dir, "README.txt.old"),
	}
	var pending []string
	for _, p := range candidates {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if err := os.Remove(p); err != nil {
			pending = append(pending, p)
		}
	}
	return pending
}
