// Package android は、adb と emulator で Android エミュレータを操作する。
package android

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/appachan/devlease/pkg/system"
)

// Backend は lease.Backend を満たす。
type Backend struct {
	Exec system.Executor
	// AVDHome は AVD の置き場所。emulator に ANDROID_AVD_HOME として渡す。
	AVDHome string
	// LogDir には、エミュレータの出力を AVD ごとのファイルで書く。
	LogDir string
}

const (
	basePort = 5554
	// bootTimeout は、起動が終わるまで待つ時間の上限。
	bootTimeout = 5 * time.Minute
	// pollInterval は、起動や停止が終わったかを確かめる間隔。
	pollInterval = 2 * time.Second
)

// Running は、起動しているエミュレータの AVD 名と serial を返す。実機は含めない。
func (b *Backend) Running(ctx context.Context) (map[string]string, error) {
	out, err := b.Exec.Run(ctx, "adb", "devices")
	if err != nil {
		return nil, err
	}
	running := map[string]string{}
	for _, serial := range parseEmulatorSerials(string(out)) {
		out, err := b.Exec.Run(ctx, "adb", "-s", serial, "emu", "avd", "name")
		if err != nil {
			// 起動の途中や終了の途中のエミュレータは、コンソールに答えない
			continue
		}
		running[strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])] = serial
	}
	return running, nil
}

// parseEmulatorSerials は、adb devices の出力から、エミュレータの serial を取り出す。
func parseEmulatorSerials(out string) []string {
	var serials []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.HasPrefix(fields[0], "emulator-") {
			serials = append(serials, fields[0])
		}
	}
	return serials
}

// Boot は、使われていないポートでエミュレータを起動し、sys.boot_completed が 1 になるまで待つ。
func (b *Backend) Boot(ctx context.Context, avd string) (string, error) {
	logPath := filepath.Join(b.LogDir, "emulator-"+avd+".log")
	var serial string
	// 起動したばかりのエミュレータは adb devices にまだ出ないので、同時に起動すると同じポートを選んでしまう。
	// ポートを選んでから、エミュレータがそのポートで待ち受けるまでを、プロセスの間で排他にする
	err := system.WithLock(ctx, filepath.Join(b.LogDir, "emulator-port.lock"), func() error {
		out, err := b.Exec.Run(ctx, "adb", "devices")
		if err != nil {
			return err
		}
		port := freePort(parseEmulatorSerials(string(out)))
		serial = fmt.Sprintf("emulator-%d", port)
		if _, err := b.Exec.Start("emulator", []string{"-avd", avd, "-port", strconv.Itoa(port), "-no-snapshot-save"}, []string{"ANDROID_AVD_HOME=" + b.AVDHome}, logPath); err != nil {
			return err
		}
		return waitListening(ctx, port, logPath)
	})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, bootTimeout)
	defer cancel()
	for {
		out, err := b.Exec.Run(ctx, "adb", "-s", serial, "shell", "getprop", "sys.boot_completed")
		if err == nil && strings.TrimSpace(string(out)) == "1" {
			break
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("%s did not finish booting within %s. The emulator output is in %s", avd, bootTimeout, logPath)
		case <-time.After(pollInterval):
		}
	}
	// そのポートに別の AVD が居座っていないかを確かめる
	out, err := b.Exec.Run(ctx, "adb", "-s", serial, "emu", "avd", "name")
	if err != nil {
		return "", err
	}
	if got := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]); got != avd {
		return "", fmt.Errorf("%s is running %s, not %s. The emulator output is in %s", serial, got, avd, logPath)
	}
	return serial, nil
}

// waitListening は、エミュレータがコンソールのポートで待ち受けるまで待つ。
func waitListening(ctx context.Context, port int, logPath string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	addr := "127.0.0.1:" + strconv.Itoa(port)
	for {
		if conn, err := net.Dial("tcp", addr); err == nil {
			return conn.Close()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the emulator did not start listening on port %d within 1 minute. The emulator output is in %s", port, logPath)
		case <-time.After(time.Second):
		}
	}
}

// freePort は、使われていない偶数のポートのうち、いちばん小さいものを返す。
func freePort(serials []string) int {
	used := map[int]bool{}
	for _, s := range serials {
		if p, err := strconv.Atoi(strings.TrimPrefix(s, "emulator-")); err == nil {
			used[p] = true
		}
	}
	p := basePort
	for used[p] {
		p += 2
	}
	return p
}

// Shutdown は、エミュレータを止め、adb から見えなくなるまで待つ。
func (b *Backend) Shutdown(ctx context.Context, avd string) error {
	running, err := b.Running(ctx)
	if err != nil {
		return err
	}
	serial, ok := running[avd]
	if !ok {
		return nil
	}
	if _, err := b.Exec.Run(ctx, "adb", "-s", serial, "emu", "kill"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		out, err := b.Exec.Run(ctx, "adb", "devices")
		if err != nil {
			return err
		}
		if !slices.Contains(parseEmulatorSerials(string(out)), serial) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not stop within 1 minute", avd)
		case <-time.After(pollInterval):
		}
	}
}

// AVD は、登録できる AVD 1 つ。
type AVD struct {
	Name string `json:"avd"`
	API  string `json:"api"`
}

// targetRe は、AVD の ini の target 行から、android- の後ろ（"36"、"36.1"、"CinnamonBun" など）を取り出す。
var targetRe = regexp.MustCompile(`(?m)^target=android-(\S+)`)

// DefaultAVDHome は、emulator と同じ規則で決めた AVD の置き場所。ANDROID_AVD_HOME があればそれ、無ければ ~/.android/avd。
func DefaultAVDHome() (string, error) {
	if d := os.Getenv("ANDROID_AVD_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".android", "avd"), nil
}

// ListAVDs は、AVD の置き場所にある <名前>.ini から、AVD 名と API レベルを読む。
func ListAVDs(dir string) ([]AVD, error) {
	inis, err := filepath.Glob(filepath.Join(dir, "*.ini"))
	if err != nil {
		return nil, err
	}
	var avds []AVD
	for _, ini := range inis {
		b, err := os.ReadFile(ini)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", ini, err)
		}
		m := targetRe.FindSubmatch(b)
		if m == nil {
			continue
		}
		avds = append(avds, AVD{Name: strings.TrimSuffix(filepath.Base(ini), ".ini"), API: string(m[1])})
	}
	return avds, nil
}

// emulator の引数は qemu-system-* にそのまま渡るので、AVD は -avd <名前> か @<名前> の形で入る。
var instanceRe = regexp.MustCompile(`qemu-system\S*\s(?:.*\s)?(?:-avd\s+|@)(\S+)`)

// Instances は、動いているエミュレータのプロセスごとに AVD 名を返す。
// adb を通さずにプロセスを見るので、起動の途中のエミュレータも数える。
func (b *Backend) Instances(ctx context.Context) ([]string, error) {
	cmds, err := system.ProcessCommands(ctx, b.Exec)
	if err != nil {
		return nil, err
	}
	return instances(cmds), nil
}

func instances(cmds []string) []string {
	var avds []string
	for _, c := range cmds {
		if m := instanceRe.FindStringSubmatch(c); m != nil {
			avds = append(avds, m[1])
		}
	}
	return avds
}
