package main

import (
	"fmt"
	"time"
    "os"

    "encoding/json"
    "net/http"
    "crypto/tls"

    "path/filepath"

	tea "github.com/charmbracelet/bubbletea"
    "github.com/NVIDIA/go-nvml/pkg/nvml"
    "github.com/shirou/gopsutil/v4/cpu"
    "github.com/shirou/gopsutil/v4/mem"
    "github.com/shirou/gopsutil/v4/disk"
    // "github.com/shirou/gopsutil/v4/net"
    // "github.com/shirou/gopsutil/v4/process"
)


type TimeStat struct {
	Time   string `json:"time"`
	Total  int    `json:"total"`
	Unique int    `json:"unique_users"`
}

type Analytics struct {
	Hourly  []TimeStat `json:"hourly"`
	Daily   []TimeStat `json:"daily"`
	Monthly []TimeStat `json:"monthly"`
}

type stats struct {
	cpuPct  float64
	ramUsed uint64
	ramTotal uint64
	diskFree uint64
	gpuName  string
	gpuUtil  uint32
	vramUsed uint64
    webHits Analytics
}

type model struct {
	data stats
}

type tickMsg time.Time

func getAnalytics() Analytics {
    // Т.к. у вас самоподписанный https на localhost, отключаем проверку сертификата
    tr := &http.Transport{
        TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
    }
    client := &http.Client{Transport: tr, Timeout: 2 * time.Second}

    req, _ := http.NewRequest("GET", "https://localhost:5173/api/stats", nil)
    req.Header.Set("x-api-key", "kuku")

    resp, err := client.Do(req)
    if err != nil {
        return Analytics{}
    }
    defer resp.Body.Close()

    var a Analytics
    json.NewDecoder(resp.Body).Decode(&a)
    return a
}

func (m model) Init() tea.Cmd {
	nvml.Init()
	return tick()
}

func tick() tea.Cmd {
	return tea.Every(time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "q" || msg.String() == "ctrl+c" {
			nvml.Shutdown()
			return m, tea.Quit
		}
	case tickMsg:
		m.data = fetchStats()
		return m, tick()
	}
	return m, nil
}

var lastWebUpdate time.Time
var cachedAnalytics Analytics


func fetchStats() stats {
	c, _ := cpu.Percent(0, false)
	v, _ := mem.VirtualMemory()
	d, _ := disk.Usage("/")

	s := stats{
		cpuPct:   c[0],
		ramUsed:  v.Used / 1024 / 1024,
		ramTotal: v.Total / 1024 / 1024,
		diskFree: d.Free / 1024 / 1024 / 1024,
	}

	// Fetch first GPU info if available
	if count, _ := nvml.DeviceGetCount(); count > 0 {
		dev, _ := nvml.DeviceGetHandleByIndex(0)
		name, _ := dev.GetName()
		u, _ := dev.GetUtilizationRates()
		mem, _ := dev.GetMemoryInfo()
		s.gpuName = name
		s.gpuUtil = u.Gpu
		s.vramUsed = mem.Used / 1024 / 1024
	}

    // Only fetch from API once per minute
    if time.Since(lastWebUpdate) > 1 * time.Minute {
        cachedAnalytics = getAnalytics()
        lastWebUpdate = time.Now()
    }

    s.webHits = cachedAnalytics
	return s
}

func (m model) View() string {
	s := "--- LLM SERVER MONITOR (Press 'q' to quit) ---\n\n"
	s += fmt.Sprintf("💻 CPU Usage:  %.2f%%\n", m.data.cpuPct)
	s += fmt.Sprintf("🧠 RAM:        %dMB / %dMB\n", m.data.ramUsed, m.data.ramTotal)
	s += fmt.Sprintf("💾 Disk Free:  %d GB\n", m.data.diskFree)
	s += "\n--- GPU STATUS ---\n"
	s += fmt.Sprintf("📟 Model:      %s\n", m.data.gpuName)
	s += fmt.Sprintf("🔥 GPU Load:   %d%%\n", m.data.gpuUtil)
	s += fmt.Sprintf("📼 VRAM Used:  %d MB\n", m.data.vramUsed)

    // s += "\n--- WEB ANALYTICS (Last 24h) ---\n"
    // if len(m.data.webHits.Hourly) > 0 {
    //     // Берем последнюю запись из часовых статов
    //     lastHour := m.data.webHits.Hourly[len(m.data.webHits.Hourly)-1]
    //     s += fmt.Sprintf("🕒 Last Hour (%s): %d hits / %d unique\n",
    //         lastHour.Time, lastHour.Total, lastHour.Unique)

    //     // Считаем сумму за 24 часа
    //     total24 := 0
    //     for _, h := range m.data.webHits.Hourly { total24 += h.Total }
    //     s += fmt.Sprintf("📈 Total 24h: %d hits\n", total24)
    // } else {
    //     s += "No data available\n"
    // }


    hourly := m.data.webHits.Hourly
	if len(hourly) > 0 {
		// Find max value for scaling the bars
		maxHits := 0
		for _, h := range hourly {
			if h.Total > maxHits {
				maxHits = h.Total
			}
		}

		// Display last 8 hours (or fewer if not available)
		start := len(hourly) - 8
		if start < 0 { start = 0 }

		for _, h := range hourly[start:] {
			bar := renderBar(h.Total, maxHits, 20)
			s += fmt.Sprintf("%s %s %3d hits (%d unique)\n",
				h.Time, bar, h.Total, h.Unique)
		}
	} else {
		s += "Waiting for data or Unauthorized...\n"
	}

	return s
}

func main() {
    p := tea.NewProgram(model{})
	if _, err := p.Run(); err != nil {
		fmt.Printf("Error: %v", err)
	}

}

// getDirSize calculates the total size of a directory in bytes
func getDirSize(path string) (int64, error) {
	var size int64
	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size, err
}

func renderBar(value, max int, width int) string {
	if max == 0 {
		return "[" + fmt.Sprintf("%*s", width, "") + "]"
	}
	filled := (value * width) / max
	if filled == 0 && value > 0 {
		filled = 1 // Show at least one block if there is data
	}
	bar := ""
	for i := 0; i < width; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}
	return "[" + bar + "]"
}
