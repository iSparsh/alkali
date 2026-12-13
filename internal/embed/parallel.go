package embed

import (
	"os/exec"
	"strconv"
	"strings"

	"github.com/sparsh/alkali/internal/config"
)

// ResolveParallel returns the configured slot count, or a conservative auto
// count when model.parallel is 0. Auto keeps a VRAM reserve and caps at 6.
func ResolveParallel(cfg *config.Config) int {
	if cfg.Model.Parallel > 0 {
		return cfg.Model.Parallel
	}
	free := gpuFreeMB()
	reserve := cfg.Model.VRAMReserveMB
	if reserve <= 0 {
		reserve = 2048
	}
	if free <= 0 {
		return 2
	}
	usable := free - reserve
	if usable <= 0 {
		return 1
	}
	// ~512 MB per slot is a conservative estimate for the small embedding
	// model plus KV/cache overhead. Cap at 4; callers can still set an exact
	// value to override.
	slots := usable / 512
	if slots < 1 {
		slots = 1
	}
	if slots > 4 {
		slots = 4
	}
	return slots
}

func gpuFreeMB() int {
	out, err := exec.Command("nvidia-smi", "--query-gpu=memory.total,memory.used", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return 0
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	parts := strings.Split(line, ",")
	if len(parts) < 2 {
		return 0
	}
	total, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
	used, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
	if total <= 0 {
		return 0
	}
	return total - used
}
