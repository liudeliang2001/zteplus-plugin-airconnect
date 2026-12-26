package applet

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Config stores user-editable global bridge settings synchronized with
// ${RPKG_CONFIG_DIR}/main.json and ui-schema.json.
type Config struct {
	EnableUPnP bool   `json:"enable_upnp"`
	EnableCast bool   `json:"enable_cast"`
	Codec      string `json:"codec"`
	Latency    string `json:"latency"`
	NameFormat string `json:"name_format"`
	BindAddr   string `json:"bind_addr"`
	PortRange  string `json:"port_range"`
	Drift      bool   `json:"drift"`
}

// DefaultConfig returns sensible defaults tuned for Xiaomi / Sonos DLNA speakers.
func DefaultConfig() Config {
	return Config{
		EnableUPnP: true,
		EnableCast: false,
		Codec:      "mp3:320",
		Latency:    "1000:2000",
		NameFormat: "%s+",
		BindAddr:   "",
		PortRange:  "49152:128",
		Drift:      true,
	}
}

var (
	codecRe     = regexp.MustCompile(`^(mp3(:\d{2,3})?|aac(:\d{2,3})?|flac(:[0-9])?(/\d{3,5})?|wav|pcm)$`)
	latencyRe   = regexp.MustCompile(`^(\d{1,5})?(:(\d{1,5}))?(:f)?$`)
	portRangeRe = regexp.MustCompile(`^\d{4,5}(:\d{1,4})?$`)
)

// Normalize validates and sanitizes Config fields cleanly.
func (c Config) Normalize() (Config, error) {
	c.Codec = strings.TrimSpace(c.Codec)
	if c.Codec == "" {
		c.Codec = "mp3:320"
	}
	if !codecRe.MatchString(c.Codec) {
		return c, fmt.Errorf("无效的音频编码格式: %q", c.Codec)
	}
	c.Latency = strings.TrimSpace(c.Latency)
	if c.Latency != "" && !latencyRe.MatchString(c.Latency) {
		return c, fmt.Errorf("无效的缓冲延迟格式（示例 1000:2000）: %q", c.Latency)
	}
	c.NameFormat = strings.TrimSpace(c.NameFormat)
	if len(c.NameFormat) > 48 || strings.ContainsAny(c.NameFormat, "\r\n\x00") {
		return c, errors.New("名称模板长度过长或包含非法字符")
	}
	c.BindAddr = strings.TrimSpace(c.BindAddr)
	if c.BindAddr != "" {
		if ip := net.ParseIP(c.BindAddr); ip == nil || ip.IsUnspecified() {
			return c, fmt.Errorf("绑定地址必须为合法局域网 IP（不可为 0.0.0.0）: %q", c.BindAddr)
		}
	}
	c.PortRange = strings.TrimSpace(c.PortRange)
	if c.PortRange != "" && !portRangeRe.MatchString(c.PortRange) {
		return c, fmt.Errorf("无效的端口范围格式（示例 49152:128）: %q", c.PortRange)
	}
	return c, nil
}

func loadConfig(path string) Config {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	// Preserve defaults for missing keys while decoding partial main.json.
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		if _, ok := m["enable_upnp"]; ok {
			_ = json.Unmarshal(raw, &cfg)
		} else {
			// Overlay only provided fields.
			if v, ok := m["enable_cast"].(bool); ok {
				cfg.EnableCast = v
			}
			if v, ok := m["codec"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.Codec = v
			}
			if v, ok := m["latency"].(string); ok {
				cfg.Latency = v
			}
			if v, ok := m["name_format"].(string); ok {
				cfg.NameFormat = v
			}
			if v, ok := m["bind_addr"].(string); ok {
				cfg.BindAddr = v
			}
			if v, ok := m["port_range"].(string); ok {
				cfg.PortRange = v
			}
			if v, ok := m["drift"].(bool); ok {
				cfg.Drift = v
			}
		}
	}
	if norm, err := cfg.Normalize(); err == nil {
		return norm
	}
	return DefaultConfig()
}

func saveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Speaker represents one discovered UPnP/DLNA or Chromecast device from
// AirConnect's auto-saved XML configuration file.
type Speaker struct {
	Protocol     string `json:"protocol"` // "upnp" | "cast"
	UDN          string `json:"udn"`
	Name         string `json:"name"`
	FriendlyName string `json:"friendly_name"`
	MAC          string `json:"mac,omitempty"`
	Enabled      bool   `json:"enabled"`
	Codec        string `json:"codec,omitempty"`
	Latency      string `json:"latency,omitempty"`
}

// ParseAirConnectXML extracts all <device> blocks from airupnp.xml or aircast.xml.
func ParseAirConnectXML(raw []byte, proto string) []Speaker {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	var speakers []Speaker
	inDevice := false
	curField := ""
	var cur Speaker
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if name == "device" {
				inDevice = true
				cur = Speaker{Protocol: proto, Enabled: true}
			} else if inDevice {
				curField = name
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if name == "device" && inDevice {
				inDevice = false
				if cur.UDN != "" {
					if cur.Name == "" {
						cur.Name = cur.FriendlyName
					}
					speakers = append(speakers, cur)
				}
			} else if inDevice && name == curField {
				curField = ""
			}
		case xml.CharData:
			if !inDevice || curField == "" {
				continue
			}
			val := strings.TrimSpace(string(t))
			switch curField {
			case "udn":
				cur.UDN = val
			case "name":
				cur.Name = val
			case "friendly_name":
				cur.FriendlyName = val
			case "mac":
				cur.MAC = val
			case "enabled":
				cur.Enabled = val != "0" && !strings.EqualFold(val, "false")
			case "codec":
				cur.Codec = val
			case "latency":
				cur.Latency = val
			}
		}
	}
	sort.Slice(speakers, func(i, j int) bool {
		if speakers[i].Protocol != speakers[j].Protocol {
			return speakers[i].Protocol < speakers[j].Protocol
		}
		return strings.ToLower(speakers[i].Name) < strings.ToLower(speakers[j].Name)
	})
	return speakers
}

var deviceBlockRe = regexp.MustCompile(`(?s)<device>.*?</device>`)

func xmlEscapeText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func setXMLTagInBlock(block, tag, val string) string {
	re := regexp.MustCompile(`(?s)<` + tag + `>.*?</` + tag + `>`)
	repl := "<" + tag + ">" + xmlEscapeText(val) + "</" + tag + ">"
	if re.MatchString(block) {
		return re.ReplaceAllString(block, repl)
	}
	return strings.Replace(block, "</device>", "  "+repl+"\n</device>", 1)
}

func deleteXMLTagInBlock(block, tag string) string {
	re := regexp.MustCompile(`(?s)[ \t]*<` + tag + `>.*?</` + tag + `>\r?\n?`)
	return re.ReplaceAllString(block, "")
}

// DevicePatch describes per-speaker edits applied to airupnp.xml / aircast.xml.
type DevicePatch struct {
	Protocol string `json:"protocol"`
	UDN      string `json:"udn"`
	Name     string `json:"name"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Codec    string `json:"codec"`
	Latency  string `json:"latency"`
}

// PatchAirConnectXML updates one <device> block matched by <udn> in place,
// leaving all other AirConnect XML tags untouched.
func PatchAirConnectXML(raw []byte, patch DevicePatch) ([]byte, error) {
	if strings.TrimSpace(patch.UDN) == "" {
		return nil, errors.New("缺少设备 UDN")
	}
	if patch.Codec != "" && !codecRe.MatchString(patch.Codec) {
		return nil, fmt.Errorf("无效的编码格式: %q", patch.Codec)
	}
	if patch.Latency != "" && !latencyRe.MatchString(patch.Latency) {
		return nil, fmt.Errorf("无效的延迟格式: %q", patch.Latency)
	}
	if len(patch.Name) > 64 || strings.ContainsAny(patch.Name, "\r\n\x00") {
		return nil, errors.New("音箱名称长度过长或包含非法字符")
	}

	wantUDN := "<udn>" + xmlEscapeText(strings.TrimSpace(patch.UDN)) + "</udn>"
	src := string(raw)
	found := false
	updated := deviceBlockRe.ReplaceAllStringFunc(src, func(block string) string {
		if !strings.Contains(block, wantUDN) {
			return block
		}
		found = true
		out := block
		if strings.TrimSpace(patch.Name) != "" {
			out = setXMLTagInBlock(out, "name", strings.TrimSpace(patch.Name))
		}
		if patch.Enabled != nil {
			if *patch.Enabled {
				out = setXMLTagInBlock(out, "enabled", "1")
			} else {
				out = setXMLTagInBlock(out, "enabled", "0")
			}
		}
		if strings.TrimSpace(patch.Codec) != "" {
			out = setXMLTagInBlock(out, "codec", strings.TrimSpace(patch.Codec))
		} else {
			out = deleteXMLTagInBlock(out, "codec")
		}
		if strings.TrimSpace(patch.Latency) != "" {
			out = setXMLTagInBlock(out, "latency", strings.TrimSpace(patch.Latency))
		} else {
			out = deleteXMLTagInBlock(out, "latency")
		}
		return out
	})
	if !found {
		return nil, errors.New("未找到对应音箱记录，请先等待自动扫描完成")
	}
	return []byte(updated), nil
}
