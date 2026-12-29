package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run explicitly on Linux with an active systemd user manager:
// GO_TEST_IMAGE_LIMITS=1 go test ./internal/api -run '^TestMediaMaximumImageMemory$' -count=1 -v
// The processing subprocess is capped at 1 GiB without swap; the ordinary unit
// suite never allocates this image or requires a user service manager.
func TestMediaMaximumImageMemory(t *testing.T) {
	if os.Getenv("GO_TEST_IMAGE_LIMITS_CHILD") == "1" {
		mediaMeasureMaximumImage(t)
		return
	}
	if os.Getenv("GO_TEST_IMAGE_LIMITS") != "1" {
		t.Skip("set GO_TEST_IMAGE_LIMITS=1 for the isolated 25M-pixel memory measurement")
	}
	if runtime.GOOS != "linux" {
		t.Skip("this measurement requires Linux /proc and systemd memory accounting")
	}
	serviceManager, err := exec.LookPath("systemd-run")
	if err != nil {
		t.Fatal("systemd-run is required to enforce the 1 GiB subprocess memory ceiling")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, serviceManager, "--user", "--wait", "--pipe", "--collect",
		"--property=MemoryMax=1G", "--property=MemorySwapMax=0", "--property=RuntimeMaxSec=85s",
		"--setenv=GOMEMLIMIT=400MiB", "--setenv=GO_TEST_IMAGE_LIMITS_CHILD=1",
		executable, "-test.run=^TestMediaMaximumImageMemory$", "-test.count=1", "-test.v", "-test.timeout=80s")
	output, err := cmd.CombinedOutput()
	t.Logf("isolated image processing result:\n%s", output)
	if err != nil {
		t.Fatalf("isolated image processing failed within 1 GiB: %v", err)
	}
}

// A procedural 16-bit image keeps fixture generation to a few PNG scanlines.
// Alpha is deliberately non-opaque so PNG cannot optimize this to RGB8/16.
type mediaMaximumImage struct{}

func (mediaMaximumImage) ColorModel() color.Model { return color.NRGBA64Model }
func (mediaMaximumImage) Bounds() image.Rectangle { return image.Rect(0, 0, 5000, 5000) }
func (mediaMaximumImage) Opaque() bool            { return false }
func (mediaMaximumImage) At(x, y int) color.Color {
	return color.NRGBA64{R: 0x2468, G: 0x8421, B: 0x5d37, A: 0xfffe}
}

func mediaMeasureMaximumImage(t *testing.T) {
	t.Helper()
	var compressed bytes.Buffer
	if err := png.Encode(&compressed, mediaMaximumImage{}); err != nil {
		t.Fatal(err)
	}
	input := compressed.Bytes()
	if len(input) < 33 || input[24] != 16 || input[25] != 6 {
		t.Fatal("maximum-image fixture must remain a 16-bit RGBA PNG")
	}
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	chunk := make([]byte, 12+len(tiff))
	binary.BigEndian.PutUint32(chunk[:4], uint32(len(tiff)))
	copy(chunk[4:8], "eXIf")
	copy(chunk[8:], tiff)
	binary.BigEndian.PutUint32(chunk[8+len(tiff):], crc32.ChecksumIEEE(chunk[4:8+len(tiff)]))
	input = append(append(append([]byte{}, input[:33]...), chunk...), input[33:]...)
	if len(input) > mediaMaxUpload || mediaEXIFOrientation(input) != 6 {
		t.Fatal("fixture must meet the public 5 MiB limit and trigger EXIF rotation")
	}
	runtime.GC()
	baseline := mediaResidentHighWater(t)
	started := time.Now()
	variants, err := mediaProcess(input)
	processingTime := time.Since(started)
	peak := mediaResidentHighWater(t)
	if err != nil {
		t.Fatal(err)
	}
	if variants.Display.Width != 1600 || variants.Display.Height != 1600 ||
		variants.Medium.Width != 800 || variants.Medium.Height != 800 ||
		variants.Thumbnail.Width != 320 || variants.Thumbnail.Height != 320 {
		t.Fatal("maximum image produced incorrectly bounded variants")
	}
	t.Logf("pixels=25000000 bitDepth=16 channels=4 orientation=6 inputBytes=%d baselineVmHWMKiB=%d peakVmHWMKiB=%d peakMiB=%.2f processSeconds=%.3f go=%s GOMEMLIMIT=%s outputBytes=%d",
		len(input), baseline, peak, float64(peak)/1024, processingTime.Seconds(), runtime.Version(), os.Getenv("GOMEMLIMIT"),
		len(variants.Display.Bytes)+len(variants.Medium.Bytes)+len(variants.Thumbnail.Bytes))
}

func mediaResidentHighWater(t *testing.T) int64 {
	t.Helper()
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmHWM:") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[2] != "kB" {
				t.Fatal("unexpected /proc VmHWM units")
			}
			peak, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return peak
		}
	}
	t.Fatal(fmt.Errorf("/proc/self/status did not contain VmHWM"))
	return 0
}
