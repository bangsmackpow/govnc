package viewer

import (
	"fmt"
	"time"

	"github.com/bangsmackpow/govnc/internal/rfb"
)

type telemetryTracker struct {
	initialized bool
	last        time.Time
	lastIn      int64
	lastOut     int64
	lastFrames  uint64
	fps         float64
	inRate      float64
	outRate     float64
}

func (t *telemetryTracker) update(now time.Time, stats rfb.Stats) bool {
	if !t.initialized {
		t.initialized = true
		t.last = now
		t.lastIn = stats.BytesIn
		t.lastOut = stats.BytesOut
		t.lastFrames = stats.Frames
		return true
	}
	elapsed := now.Sub(t.last).Seconds()
	if elapsed < 0.25 {
		return false
	}
	dFrames := float64(stats.Frames - t.lastFrames)
	dIn := float64(stats.BytesIn - t.lastIn)
	dOut := float64(stats.BytesOut - t.lastOut)
	if dFrames < 0 {
		dFrames = 0
	}
	if dIn < 0 {
		dIn = 0
	}
	if dOut < 0 {
		dOut = 0
	}
	t.fps = dFrames / elapsed
	t.inRate = dIn / elapsed
	t.outRate = dOut / elapsed
	t.last = now
	t.lastIn = stats.BytesIn
	t.lastOut = stats.BytesOut
	t.lastFrames = stats.Frames
	return true
}

func formatByteRate(bytesPerSecond float64) string {
	if bytesPerSecond >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", bytesPerSecond/(1024*1024))
	}
	if bytesPerSecond >= 1024 {
		return fmt.Sprintf("%.0f KB", bytesPerSecond/1024)
	}
	return fmt.Sprintf("%.0f B", bytesPerSecond)
}

func (t *telemetryTracker) String() string {
	if !t.initialized {
		return ""
	}
	return fmt.Sprintf("%.1f fps · %s/s in · %s/s out", t.fps, formatByteRate(t.inRate), formatByteRate(t.outRate))
}
