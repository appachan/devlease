// Package ios は、simctl で iOS シミュレータを操作し、xcodebuild で WebDriverAgent（WDA）を動かす。
package ios

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/appachan/devlease/pkg/owner"
	"github.com/appachan/devlease/pkg/system"
)

// Backend は lease.Backend を満たす。
type Backend struct {
	Exec system.Executor
}

// Simulator は、simctl が返すシミュレータ 1 つ。
type Simulator struct {
	UDID    string `json:"udid"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	State   string `json:"state"`
}

// List は、使えるシミュレータをすべて返す。
func (b *Backend) List(ctx context.Context) ([]Simulator, error) {
	return b.list(ctx, "available")
}

func (b *Backend) list(ctx context.Context, filter string) ([]Simulator, error) {
	out, err := b.Exec.Run(ctx, "xcrun", "simctl", "list", "devices", filter, "--json")
	if err != nil {
		return nil, err
	}
	return parseList(out)
}

func parseList(out []byte) ([]Simulator, error) {
	var v struct {
		Devices map[string][]Simulator `json:"devices"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("cannot parse the output of simctl: %w", err)
	}
	var sims []Simulator
	for rt, devs := range v.Devices {
		// com.apple.CoreSimulator.SimRuntime.iOS-27-2 → 27.2
		name := rt[strings.LastIndex(rt, ".")+1:]
		if !strings.HasPrefix(name, "iOS-") {
			continue
		}
		for _, d := range devs {
			d.Runtime = strings.ReplaceAll(strings.TrimPrefix(name, "iOS-"), "-", ".")
			sims = append(sims, d)
		}
	}
	return sims, nil
}

// Running は、起動しているシミュレータの UDID を返す。値（serial）は空。
func (b *Backend) Running(ctx context.Context) (map[string]string, error) {
	sims, err := b.list(ctx, "booted")
	if err != nil {
		return nil, err
	}
	running := map[string]string{}
	for _, s := range sims {
		running[s.UDID] = ""
	}
	return running, nil
}

// Boot は、シミュレータを起動し、起動が終わるまで待つ。
func (b *Backend) Boot(ctx context.Context, udid string) (string, error) {
	// bootstatus -b は、止まっていれば起動してから、起動が終わるまで待つ
	if _, err := b.Exec.Run(ctx, "xcrun", "simctl", "bootstatus", udid, "-b"); err != nil {
		return "", err
	}
	return "", nil
}

// Shutdown は、シミュレータを止める。
func (b *Backend) Shutdown(ctx context.Context, udid string) error {
	_, err := b.Exec.Run(ctx, "xcrun", "simctl", "shutdown", udid)
	return err
}

// WDA は、WebDriverAgent のビルドと起動を扱う。
type WDA struct {
	Exec system.Executor
	// LogDir には、xcodebuild の出力をポートごとのファイルで書く。
	LogDir string
}

// Build は、WDA を build-for-testing でビルドし、できた .xctestrun の場所を返す。
func (w *WDA) Build(ctx context.Context, project, derivedDataPath string) (string, error) {
	// .xctestrun の名前には SDK の版が入る。Xcode を上げてビルドし直すと前の版の分が残るので、先に消す
	old, err := filepath.Glob(filepath.Join(derivedDataPath, "Build", "Products", "*.xctestrun"))
	if err != nil {
		return "", err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return "", fmt.Errorf("cannot remove the old %s: %w", f, err)
		}
	}
	if _, err := w.Exec.Run(ctx, "xcodebuild", "build-for-testing",
		"-project", project, "-scheme", "WebDriverAgentRunner",
		"-destination", "generic/platform=iOS Simulator",
		"-derivedDataPath", derivedDataPath); err != nil {
		return "", err
	}
	matches, err := filepath.Glob(filepath.Join(derivedDataPath, "Build", "Products", "*.xctestrun"))
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected exactly one .xctestrun in %s, found %d", derivedDataPath, len(matches))
	}
	return matches[0], nil
}

// Start は、シミュレータで WDA を起動し、GET /status が返るまで待って、xcodebuild の PID を返す。
func (w *WDA) Start(ctx context.Context, xctestrun, udid string, port int) (int, error) {
	logPath := filepath.Join(w.LogDir, "wda-"+strconv.Itoa(port)+".log")
	// 前の WDA が残っていると、その応答を新しい WDA の応答と取り違えるので、ポートが空いていることを確かめる
	if conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
		_ = conn.Close()
		return 0, fmt.Errorf("port %d is already in use. Run lsof -i :%d to find the process using it", port, port)
	}
	portRun, err := w.xctestrunForPort(ctx, xctestrun, port)
	if err != nil {
		return 0, err
	}
	pid, err := w.Exec.Start("xcodebuild", []string{"test-without-building",
		"-xctestrun", portRun,
		"-destination", "platform=iOS Simulator,id=" + udid}, nil, logPath)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, wdaTimeout)
	defer cancel()
	url := URL(port) + "/status"
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return pid, nil
			}
		}
		select {
		case <-ctx.Done():
			Stop(pid)
			return 0, fmt.Errorf("WDA did not respond within %s. The xcodebuild output is in %s", wdaTimeout, logPath)
		case <-time.After(time.Second):
		}
	}
}

// xctestrunForPort は、待ち受けるポートを書き込んだ .xctestrun の複製を作る。
// WDA はポートを環境変数 USE_PORT で受け取る。test-without-building はビルドしないので、
// コマンドラインの USE_PORT=... は届かず、.xctestrun に書かれた値（ビルドしたときの空の値）が使われるため。
// 複製は元と同じディレクトリに置く。.xctestrun の中のパスは、そのディレクトリを基準に解決される。
func (w *WDA) xctestrunForPort(ctx context.Context, xctestrun string, port int) (string, error) {
	b, err := os.ReadFile(xctestrun)
	if err != nil {
		return "", fmt.Errorf("cannot read the .xctestrun file. Rebuild WDA with devlease wda build: %w", err)
	}
	dst := strings.TrimSuffix(xctestrun, ".xctestrun") + "-port" + strconv.Itoa(port) + ".xctestrun"
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return "", fmt.Errorf("cannot copy the .xctestrun file: %w", err)
	}
	// MJPEG の配信も既定では全 WDA が同じポート（9100）を使うので、ずらす
	for key, value := range map[string]int{"USE_PORT": port, "MJPEG_SERVER_PORT": port + 1000} {
		if _, err := w.Exec.Run(ctx, "plutil", "-replace", "WebDriverAgentRunner.EnvironmentVariables."+key, "-string", strconv.Itoa(value), dst); err != nil {
			return "", err
		}
	}
	return dst, nil
}

// URL は、ポートの WDA の URL。
func URL(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) }

// Stop は、WDA を動かしている xcodebuild を止める。PID が使い回されて別のプロセスになっていれば止めない。
func Stop(pid int) {
	if comm, ok, err := owner.Command(pid); err != nil || !ok || comm != "xcodebuild" {
		return
	}
	// Start で新しいセッションにしたので、PID がプロセスグループの ID になる。子のテストランナーごと止める
	_ = syscall.Kill(-pid, syscall.SIGTERM)
}

// wdaTimeout は、WDA が GET /status に応答するまで待つ時間の上限。
const wdaTimeout = 3 * time.Minute

// launchd_sim は、シミュレータ 1 台ごとに 1 つ動く。引数のパスに UDID が入る。
var instanceRe = regexp.MustCompile(`launchd_sim\s.*/([0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12})/`)

// Instances は、動いているシミュレータの launchd_sim ごとに UDID を返す。
// simctl の一覧に出ない、Xcode が並列テストのために複製したシミュレータも数える。
func (b *Backend) Instances(ctx context.Context) ([]string, error) {
	cmds, err := system.ProcessCommands(ctx, b.Exec)
	if err != nil {
		return nil, err
	}
	return instances(cmds), nil
}

func instances(cmds []string) []string {
	var udids []string
	for _, c := range cmds {
		if m := instanceRe.FindStringSubmatch(c); m != nil {
			udids = append(udids, m[1])
		}
	}
	return udids
}
