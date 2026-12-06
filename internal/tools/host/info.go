package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	commandrun "github.com/keshon/gektor/internal/tools/command"
)

func hostInfo(ctx context.Context, group, root string) map[string]any {
	result := map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH}
	if group == "hardware" {
		result["logical_cpus"] = runtime.NumCPU()
	}
	var program string
	var args []string
	switch runtime.GOOS {
	case "windows":
		program = "powershell.exe"
		script := "Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,BuildNumber | ConvertTo-Json -Compress"
		if group == "hardware" {
			script = "@{cpu=@(Get-CimInstance Win32_Processor | Select-Object Name,NumberOfCores,NumberOfLogicalProcessors);ram_bytes=(Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory;gpu=@(Get-CimInstance Win32_VideoController | Select-Object Name)} | ConvertTo-Json -Depth 4 -Compress"
			result["gpu_memory"] = "unavailable: Win32_VideoController.AdapterRAM is unreliable for modern GPUs"
		}
		args = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $ErrorActionPreference='Stop'; " + script}
	case "darwin":
		program, args = "sw_vers", nil
		if group == "hardware" {
			program, args = "system_profiler", []string{"SPHardwareDataType", "SPDisplaysDataType", "-json"}
		}
	case "linux":
		if group == "os" {
			program, args = "uname", []string{"-sr"}
			if b, err := os.ReadFile("/etc/os-release"); err == nil {
				result["distribution"] = string(b)
			}
		} else {
			program, args = "lscpu", []string{"-J"}
			if b, err := os.ReadFile("/proc/meminfo"); err == nil {
				result["memory"] = strings.SplitN(string(b), "\n", 2)[0]
			}
			result["gpu"] = "unavailable; query a vendor utility if needed"
		}
	default:
		result["details_unavailable"] = "no host probe for this OS"
		return result
	}
	out, err := commandrun.Program(ctx, program, args, root, 15*time.Second)
	if err != nil {
		result["details_unavailable"] = err.Error()
	}
	if strings.TrimSpace(out) != "" {
		var structured any
		if json.Unmarshal([]byte(out), &structured) == nil {
			result["details"] = structured
		} else {
			result["details"] = strings.TrimSpace(out)
		}
	}
	if group == "hardware" && ctx.Err() == nil {
		if program, err := exec.LookPath("nvidia-smi"); err == nil {
			gpu, probeErr := commandrun.Program(ctx, program, []string{"--query-gpu=name,memory.total", "--format=csv,noheader"}, root, 5*time.Second)
			if probeErr == nil {
				result["nvidia_gpu"] = strings.TrimSpace(gpu)
				delete(result, "gpu_memory")
				delete(result, "gpu")
			} else {
				result["nvidia_unavailable"] = probeErr.Error()
			}
		}
	}
	return result
}
