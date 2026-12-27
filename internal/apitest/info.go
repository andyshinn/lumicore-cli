package apitest

import "net/http"

// Info is what GET /info answers. Its fields are in the order of the device.
type Info struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Firmware struct {
		Build     string `json:"build"`
		Slot      string `json:"slot"`
		Confirmed bool   `json:"confirmed"`
	} `json:"firmware"`
	Chip struct {
		Model string `json:"model"`
		Cores int    `json:"cores"`
	} `json:"chip"`
	FlashSize int `json:"flash_size"`
	Heap      struct {
		Free    int `json:"free"`
		MinFree int `json:"min_free"`
	} `json:"heap"`
	UptimeS int `json:"uptime_s"`
	Network struct {
		Connected    bool   `json:"connected"`
		PortalActive bool   `json:"portal_active"`
		SSID         string `json:"ssid"`
		IP           string `json:"ip"`
		Hostname     string `json:"hostname"`
	} `json:"network"`
	Light struct {
		FPS         int  `json:"fps"`
		RenderUS    int  `json:"render_us"`
		WireUS      int  `json:"wire_us"`
		MaxLateUS   int  `json:"max_late_us"`
		EstimatedMA int  `json:"estimated_ma"`
		Limited     bool `json:"limited"`
	} `json:"light"`
}

func newInfo() Info {
	var i Info
	i.ID, i.Version = "0102a3040abc", "0.1.0"
	i.Firmware.Build, i.Firmware.Slot, i.Firmware.Confirmed = "d6d4d7dad61c925c", "ota_0", true
	i.Chip.Model, i.Chip.Cores, i.FlashSize = "esp32", 2, 4<<20
	i.Heap.Free, i.Heap.MinFree, i.UptimeS = 97608, 79476, 4323
	i.Network.Connected, i.Network.SSID = true, "Example"
	i.Network.IP, i.Network.Hostname = "192.0.2.10", "lumicore"
	i.Light.FPS, i.Light.RenderUS, i.Light.WireUS, i.Light.EstimatedMA = 60, 3447, 7480, 169
	return i
}

func infoRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/info", handle: func(d *Device, _ Request) response { return ok(d.Info) }},
		{method: http.MethodGet, path: "/auth", auth: true, handle: func(*Device, Request) response { return noContent() }},
	}
}
