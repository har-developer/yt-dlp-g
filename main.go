package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	webview "github.com/webview/webview_go"
)

//go:embed web/index.html
var webFS embed.FS

const (
	maxLogLines        = 500
	autoUpdateInterval = 24 * time.Hour
)

var progressRegex = regexp.MustCompile(`\[download\]\s+(\d+(?:\.\d+)?)%`)

type Config struct {
	DownloadDir     string `json:"downloadDir"`
	Channel         string `json:"channel"`
	LastUpdateCheck string `json:"lastUpdateCheck"`
}

type AppState struct {
	mu             sync.Mutex
	baseDir        string
	binDir         string
	ytdlpPath      string
	ffmpegPath     string
	ffprobePath    string
	configPath     string
	config         Config
	status         string
	progress       float64
	downloadResult string
	downloadError  string
	setupProgress  float64
	setupResult    string
	setupMessage   string
	logs           []string
	ytdlpVersion   string
	ytdlpFound     bool
	ffmpegFound    bool
	ffmpegInBin    bool
}

func main() {
	app := newAppState()
	app.initPaths()
	app.loadConfig()
	app.checkTools()

	if app.shouldAutoUpdate() {
		go func() {
			app.appendLog("[Auto-Update] Checking for updates...")
			if err := app.startUpdate(app.getChannel()); err != nil {
				app.appendLog(fmt.Sprintf("[Auto-Update] Skipped: %v", err))
			}
		}()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", app.handleIndex)
	mux.HandleFunc("/api/status", app.handleStatus)
	mux.HandleFunc("/api/install", app.handleInstall)
	mux.HandleFunc("/api/download", app.handleDownload)
	mux.HandleFunc("/api/update", app.handleUpdate)
	mux.HandleFunc("/api/shutdown", app.handleShutdown)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Printf("Failed to start server: %v\n", err)
		os.Exit(1)
	}

	url := fmt.Sprintf("http://%s", listener.Addr().String())
	fmt.Println("yt-dlp:G started:", url)

	go func() {
		if err := http.Serve(listener, mux); err != nil {
			fmt.Printf("Server stopped: %v\n", err)
		}
	}()

	w := webview.New(false)
	defer w.Destroy()
	w.SetTitle("yt-dlp:G")
	w.SetSize(900, 700, webview.HintMin)
	w.SetSize(1000, 760, webview.HintNone)
	w.Navigate(url)
	w.Run()
}

func newAppState() *AppState {
	return &AppState{
		status: "idle",
		logs:   []string{"[System] yt-dlp:G started."},
	}
}

func (a *AppState) initPaths() {
	exePath, err := os.Executable()
	baseDir := "."
	if err == nil {
		baseDir = filepath.Dir(exePath)
	}
	if _, err := os.Stat(filepath.Join(baseDir, "bin")); os.IsNotExist(err) {
		if cwd, err := os.Getwd(); err == nil {
			if _, err := os.Stat(filepath.Join(cwd, "bin")); err == nil {
				baseDir = cwd
			}
		}
	}

	a.baseDir = baseDir
	a.binDir = filepath.Join(baseDir, "bin")
	a.configPath = filepath.Join(baseDir, "config.json")

	ytName := "yt-dlp"
	ffName := "ffmpeg"
	fpName := "ffprobe"
	if runtime.GOOS == "windows" {
		ytName = "yt-dlp.exe"
		ffName = "ffmpeg.exe"
		fpName = "ffprobe.exe"
	}
	a.ytdlpPath = filepath.Join(a.binDir, ytName)
	a.ffmpegPath = filepath.Join(a.binDir, ffName)
	a.ffprobePath = filepath.Join(a.binDir, fpName)
}

func (a *AppState) loadConfig() {
	homeDir, _ := os.UserHomeDir()
	defaultDownloadDir := filepath.Join(homeDir, "Downloads")

	a.config = Config{
		DownloadDir: defaultDownloadDir,
		Channel:     "stable",
	}

	data, err := os.ReadFile(a.configPath)
	if err == nil {
		var loaded Config
		if json.Unmarshal(data, &loaded) == nil {
			if loaded.DownloadDir != "" {
				a.config.DownloadDir = loaded.DownloadDir
			}
			if loaded.Channel == "stable" || loaded.Channel == "nightly" {
				a.config.Channel = loaded.Channel
			}
			a.config.LastUpdateCheck = loaded.LastUpdateCheck
		}
	}
	a.saveConfigLocked()
}

func (a *AppState) saveConfigLocked() {
	data, err := json.MarshalIndent(a.config, "", "  ")
	if err == nil {
		_ = os.WriteFile(a.configPath, data, 0644)
	}
}

func (a *AppState) getChannel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.config.Channel
}

func (a *AppState) shouldAutoUpdate() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ytdlpFound {
		return false
	}
	if a.config.LastUpdateCheck == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339, a.config.LastUpdateCheck)
	if err != nil {
		return true
	}
	return time.Since(last) >= autoUpdateInterval
}

func (a *AppState) checkTools() {
	a.checkYtdlpVersion()
	a.checkFfmpeg()
}

func (a *AppState) checkYtdlpVersion() {
	if _, err := os.Stat(a.ytdlpPath); os.IsNotExist(err) {
		a.mu.Lock()
		a.ytdlpFound = false
		a.ytdlpVersion = ""
		a.mu.Unlock()
		a.appendLog(fmt.Sprintf("[Warning] yt-dlp not found: %s", a.ytdlpPath))
		return
	}

	cmd := exec.Command(a.ytdlpPath, "--version")
	out, err := cmd.Output()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.ytdlpFound = false
		a.ytdlpVersion = "Error"
		return
	}
	a.ytdlpFound = true
	a.ytdlpVersion = strings.TrimSpace(string(out))
}

func (a *AppState) checkFfmpeg() {
	inBin := false
	found := false
	if _, err := os.Stat(a.ffmpegPath); err == nil {
		inBin = true
		found = true
	} else if _, err := exec.LookPath("ffmpeg"); err == nil {
		found = true
	}

	a.mu.Lock()
	a.ffmpegInBin = inBin
	a.ffmpegFound = found
	a.mu.Unlock()

	if !found {
		a.appendLog("[Warning] ffmpeg not found")
	}
}

func (a *AppState) appendLog(line string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = append(a.logs, line)
	if len(a.logs) > maxLogLines {
		a.logs = a.logs[len(a.logs)-maxLogLines:]
	}
}

func (a *AppState) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "Failed to load HTML", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (a *AppState) handleStatus(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	lastCheckDisplay := "Never"
	if a.config.LastUpdateCheck != "" {
		if t, err := time.Parse(time.RFC3339, a.config.LastUpdateCheck); err == nil {
			lastCheckDisplay = t.Local().Format("2006-01-02 15:04:05")
		}
	}
	resp := map[string]any{
		"status":          a.status,
		"progress":        a.progress,
		"downloadResult":  a.downloadResult,
		"downloadError":   a.downloadError,
		"setupProgress":   a.setupProgress,
		"setupResult":     a.setupResult,
		"setupMessage":    a.setupMessage,
		"logs":            append([]string(nil), a.logs...),
		"ytdlpFound":      a.ytdlpFound,
		"ytdlpVersion":    a.ytdlpVersion,
		"ffmpegFound":     a.ffmpegFound,
		"channel":         a.config.Channel,
		"downloadDir":     a.config.DownloadDir,
		"lastUpdateCheck": lastCheckDisplay,
	}
	a.mu.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(resp)
}

func (a *AppState) handleInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := a.startInstall(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *AppState) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL         string `json:"url"`
		Format      string `json:"format"`
		DownloadDir string `json:"downloadDir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.URL == "" || req.DownloadDir == "" {
		http.Error(w, "URL and save folder are required", http.StatusBadRequest)
		return
	}

	if err := a.startDownload(req.URL, req.Format, req.DownloadDir); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *AppState) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.Channel != "stable" && req.Channel != "nightly" {
		http.Error(w, "Invalid channel", http.StatusBadRequest)
		return
	}

	if err := a.startUpdate(req.Channel); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *AppState) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusOK)
	go func() {
		time.Sleep(150 * time.Millisecond)
		os.Exit(0)
	}()
}

// --- インストーラー処理 ---

func (a *AppState) startInstall() error {
	a.mu.Lock()
	if a.status != "idle" {
		a.mu.Unlock()
		return fmt.Errorf("another task is currently running")
	}
	needYtdlp := !a.ytdlpFound
	needFfmpeg := !a.ffmpegFound
	if !needYtdlp && !needFfmpeg {
		a.mu.Unlock()
		return fmt.Errorf("all tools are already installed")
	}
	a.status = "installing"
	a.setupProgress = 0
	a.setupResult = ""
	a.setupMessage = "Preparing..."
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.status = "idle"
			a.mu.Unlock()
		}()

		if err := os.MkdirAll(a.binDir, 0755); err != nil {
			a.failInstall(fmt.Sprintf("Failed to create bin folder: %v", err))
			return
		}

		ytStart, ytEnd := 0.0, 100.0
		ffStart, ffEnd := 0.0, 92.0
		if needYtdlp && needFfmpeg {
			ytStart, ytEnd = 0.0, 35.0
			ffStart, ffEnd = 35.0, 92.0
		}

		if needYtdlp {
			a.setSetupState(ytStart, "Downloading yt-dlp...")
			a.appendLog("[Install] Downloading yt-dlp...")
			if err := a.installYtdlp(ytStart, ytEnd); err != nil {
				a.failInstall(fmt.Sprintf("yt-dlp install failed: %v", err))
				return
			}
		}

		if needFfmpeg {
			a.setSetupState(ffStart, "Downloading ffmpeg...")
			a.appendLog("[Install] Downloading ffmpeg...")
			if err := a.installFfmpeg(ffStart, ffEnd); err != nil {
				a.failInstall(fmt.Sprintf("ffmpeg install failed: %v", err))
				return
			}
		}

		a.checkTools()

		a.mu.Lock()
		ok := a.ytdlpFound && a.ffmpegFound
		a.mu.Unlock()
		if !ok {
			a.failInstall("Installed tools could not be verified")
			return
		}

		a.mu.Lock()
		a.setupProgress = 100
		a.setupResult = "success"
		a.setupMessage = "Success"
		a.mu.Unlock()
		a.appendLog("[Install Done] All required tools installed successfully.")
	}()

	return nil
}

func (a *AppState) setSetupState(pct float64, msg string) {
	a.mu.Lock()
	a.setupProgress = pct
	a.setupMessage = msg
	a.mu.Unlock()
}

func (a *AppState) failInstall(msg string) {
	a.appendLog("[Install Error] " + msg)
	a.mu.Lock()
	a.setupResult = "error"
	a.setupMessage = "Error: " + msg
	a.mu.Unlock()
}

func (a *AppState) installYtdlp(startPct, endPct float64) error {
	var dlURL string
	switch runtime.GOOS {
	case "windows":
		dlURL = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe"
	case "darwin":
		dlURL = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos"
	default:
		if runtime.GOARCH == "arm64" {
			dlURL = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux_aarch64"
		} else {
			dlURL = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux"
		}
	}

	tmpFile := a.ytdlpPath + ".tmp"
	defer os.Remove(tmpFile)

	if err := a.downloadWithProgress(dlURL, tmpFile, startPct, endPct); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpFile, 0755); err != nil {
			return err
		}
	}
	return os.Rename(tmpFile, a.ytdlpPath)
}

func (a *AppState) installFfmpeg(startPct, endPct float64) error {
	if runtime.GOOS == "darwin" {
		return fmt.Errorf("please install ffmpeg with Homebrew: brew install ffmpeg")
	}

	var dlURL string
	var ext string
	if runtime.GOOS == "windows" {
		dlURL = "https://github.com/yt-dlp/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-win64-gpl.zip"
		ext = ".zip"
	} else {
		if runtime.GOARCH == "arm64" {
			dlURL = "https://github.com/yt-dlp/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-linuxarm64-gpl.tar.xz"
		} else {
			dlURL = "https://github.com/yt-dlp/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-linux64-gpl.tar.xz"
		}
		ext = ".tar.xz"
	}

	tmpDir, err := os.MkdirTemp(a.binDir, ".ffmpeg-tmp-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, "ffmpeg"+ext)
	if err := a.downloadWithProgress(dlURL, archivePath, startPct, endPct); err != nil {
		return err
	}

	a.setSetupState(endPct, "Extracting ffmpeg...")

	if runtime.GOOS == "windows" {
		if err := extractFfmpegZip(archivePath, a.ffmpegPath, a.ffprobePath); err != nil {
			return err
		}
	} else {
		extractDir := filepath.Join(tmpDir, "extracted")
		if err := os.MkdirAll(extractDir, 0755); err != nil {
			return err
		}
		cmd := exec.Command("tar", "-xf", archivePath, "-C", extractDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("tar failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
		if err := moveExtractedBinaries(extractDir, a.ffmpegPath, a.ffprobePath); err != nil {
			return err
		}
	}
	return nil
}

func (a *AppState) downloadWithProgress(dlURL, destPath string, startPct, endPct float64) error {
	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   0,
	}

	resp, err := client.Get(dlURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 32*1024)

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			downloaded += int64(n)
			if total > 0 {
				pct := startPct + (endPct-startPct)*(float64(downloaded)/float64(total))
				a.mu.Lock()
				a.setupProgress = pct
				a.mu.Unlock()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}

	a.mu.Lock()
	a.setupProgress = endPct
	a.mu.Unlock()
	return nil
}

func extractFfmpegZip(zipPath, ffmpegDest, ffprobeDest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	foundFF := false
	for _, f := range r.File {
		base := filepath.Base(f.Name)
		var dest string
		if base == filepath.Base(ffmpegDest) {
			dest = ffmpegDest
			foundFF = true
		} else if base == filepath.Base(ffprobeDest) {
			dest = ffprobeDest
		} else {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp := dest + ".tmp"
		out, err := os.Create(tmp)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if copyErr != nil {
			os.Remove(tmp)
			return copyErr
		}
		if err := os.Rename(tmp, dest); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if !foundFF {
		return fmt.Errorf("ffmpeg binary not found in archive")
	}
	return nil
}

func moveExtractedBinaries(rootDir, ffmpegDest, ffprobeDest string) error {
	foundFF := false
	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		name := d.Name()
		var dest string
		if name == filepath.Base(ffmpegDest) {
			dest = ffmpegDest
			foundFF = true
		} else if name == filepath.Base(ffprobeDest) {
			dest = ffprobeDest
		} else {
			return nil
		}
		if err := os.Chmod(path, 0755); err != nil {
			return err
		}
		return os.Rename(path, dest)
	})
	if err != nil {
		return err
	}
	if !foundFF {
		return fmt.Errorf("ffmpeg binary not found in archive")
	}
	return nil
}

// --- ダウンロード・更新処理 ---

func (a *AppState) startDownload(url, format, downloadDir string) error {
	a.mu.Lock()
	if !a.ytdlpFound || !a.ffmpegFound {
		a.mu.Unlock()
		return fmt.Errorf("required tools not installed")
	}
	if a.status != "idle" {
		a.mu.Unlock()
		return fmt.Errorf("another task is currently running")
	}
	a.status = "downloading"
	a.progress = 0
	a.downloadResult = ""
	a.downloadError = ""
	a.config.DownloadDir = downloadDir
	a.saveConfigLocked()
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.status = "idle"
			a.mu.Unlock()
		}()

		if err := os.MkdirAll(downloadDir, 0755); err != nil {
			msg := fmt.Sprintf("Failed to create save folder: %v", err)
			a.appendLog("[Error] " + msg)
			a.mu.Lock()
			a.downloadResult = "error"
			a.downloadError = "Error: " + msg
			a.mu.Unlock()
			return
		}

		args := []string{
			"--newline",
			"--progress",
			"--encoding", "utf-8",
			"-N", "4",
			"-P", downloadDir,
		}

		if a.ffmpegInBin {
			args = append(args, "--ffmpeg-location", a.binDir)
		}

		switch format {
		case "mp3":
			args = append(args, "-x", "--audio-format", "mp3")
		default:
			args = append(args, "-x", "--audio-format", "m4a")
		}
		args = append(args, url)

		a.appendLog("----------------------------------------")
		a.appendLog(fmt.Sprintf("[Download Started] Format: %s / URL: %s", format, url))

		cmd := exec.Command(a.ytdlpPath, args...)
		cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			a.appendLog(fmt.Sprintf("[Error] Failed to create stdout pipe: %v", err))
			a.mu.Lock()
			a.downloadResult = "error"
			a.downloadError = "Error: Failed to create stdout pipe"
			a.mu.Unlock()
			return
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			a.appendLog(fmt.Sprintf("[Error] Failed to create stderr pipe: %v", err))
			a.mu.Lock()
			a.downloadResult = "error"
			a.downloadError = "Error: Failed to create stderr pipe"
			a.mu.Unlock()
			return
		}

		if err := cmd.Start(); err != nil {
			a.appendLog(fmt.Sprintf("[Error] Failed to start yt-dlp: %v", err))
			a.mu.Lock()
			a.downloadResult = "error"
			a.downloadError = "Error: Failed to start yt-dlp"
			a.mu.Unlock()
			return
		}

		var errMu sync.Mutex
		var lastErr string

		var wg sync.WaitGroup
		wg.Add(2)
		go a.streamOutput(&wg, stdout, true, &errMu, &lastErr)
		go a.streamOutput(&wg, stderr, false, &errMu, &lastErr)
		wg.Wait()

		if err := cmd.Wait(); err != nil {
			a.appendLog(fmt.Sprintf("[Failed] Download exited with error: %v", err))
			errMu.Lock()
			detail := lastErr
			errMu.Unlock()
			a.mu.Lock()
			a.downloadResult = "error"
			if detail != "" {
				a.downloadError = "Error: " + detail
			} else {
				a.downloadError = fmt.Sprintf("Error: %v", err)
			}
			a.mu.Unlock()
		} else {
			a.mu.Lock()
			a.progress = 100
			a.downloadResult = "success"
			a.downloadError = ""
			a.mu.Unlock()
			a.appendLog("[Done] Download completed successfully.")
		}
	}()

	return nil
}

func (a *AppState) streamOutput(wg *sync.WaitGroup, r io.Reader, parseProgress bool, errMu *sync.Mutex, lastErr *string) {
	defer wg.Done()
	scanner := bufio.NewScanner(r)
	scanner.Split(splitLinesOrCR)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if parseProgress {
			if m := progressRegex.FindStringSubmatch(line); len(m) == 2 {
				var pct float64
				if _, err := fmt.Sscanf(m[1], "%f", &pct); err == nil {
					a.mu.Lock()
					a.progress = pct
					a.mu.Unlock()
				}
			}
		}
		if strings.Contains(line, "ERROR:") {
			errMu.Lock()
			*lastErr = strings.TrimSpace(strings.TrimPrefix(line, "ERROR:"))
			errMu.Unlock()
		}
		a.appendLog(line)
	}
}

func (a *AppState) startUpdate(channel string) error {
	a.mu.Lock()
	if !a.ytdlpFound {
		a.mu.Unlock()
		return fmt.Errorf("yt-dlp not found")
	}
	if a.status != "idle" {
		a.mu.Unlock()
		return fmt.Errorf("another task is running; update blocked")
	}
	a.status = "updating"
	a.config.Channel = channel
	a.saveConfigLocked()
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.status = "idle"
			a.mu.Unlock()
		}()

		a.appendLog("----------------------------------------")
		a.appendLog(fmt.Sprintf("[Update Started] Updating yt-dlp to %s channel...", channel))

		cmd := exec.Command(a.ytdlpPath, "--update-to", channel)
		out, err := cmd.CombinedOutput()
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if strings.TrimSpace(line) != "" {
				a.appendLog("[Update] " + strings.TrimSpace(line))
			}
		}

		a.mu.Lock()
		a.config.LastUpdateCheck = time.Now().Format(time.RFC3339)
		a.saveConfigLocked()
		a.mu.Unlock()

		if err != nil {
			a.appendLog(fmt.Sprintf("[Update Error] Failed: %v", err))
		} else {
			a.checkYtdlpVersion()
			a.appendLog(fmt.Sprintf("[Update Done] Current version: %s", a.ytdlpVersion))
		}
	}()

	return nil
}

func splitLinesOrCR(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			return i + 2, data[0:i], nil
		}
		return i + 1, data[0:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}
