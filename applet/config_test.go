package applet

import (
	"strings"
	"testing"
)

func TestConfigNormalize(t *testing.T) {
	cfg, err := DefaultConfig().Normalize()
	if err != nil {
		t.Fatalf("default config rejected: %v", err)
	}
	if cfg.Codec != "mp3:320" || cfg.Latency != "1000:2000" {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	bad := DefaultConfig()
	bad.Codec = "ogg;rm -rf /"
	if _, err := bad.Normalize(); err == nil {
		t.Fatal("expected invalid codec to be rejected")
	}

	badIP := DefaultConfig()
	badIP.BindAddr = "0.0.0.0"
	if _, err := badIP.Normalize(); err == nil {
		t.Fatal("expected 0.0.0.0 bind addr to be rejected")
	}

	goodIP := DefaultConfig()
	goodIP.BindAddr = "192.168.5.1"
	if _, err := goodIP.Normalize(); err != nil {
		t.Fatalf("valid LAN IP rejected: %v", err)
	}
}

func TestParseAndPatchAirConnectXML(t *testing.T) {
	sample := []byte(`<?xml version="1.0"?>
<airupnp>
<common>
  <codec>mp3:320</codec>
</common>
<device>
  <udn>uuid:11111111-2222-3333-4444-555555555555</udn>
  <name>小爱音箱 Pro+</name>
  <friendly_name>小爱音箱 Pro</friendly_name>
  <mac>aa:bb:cc:dd:ee:01</mac>
  <enabled>1</enabled>
</device>
<device>
  <udn>uuid:aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</udn>
  <name>客厅 Sonos+</name>
  <friendly_name>客厅 Sonos</friendly_name>
  <mac>aa:bb:cc:dd:ee:02</mac>
  <enabled>0</enabled>
</device>
</airupnp>
`)
	speakers := ParseAirConnectXML(sample, "upnp")
	if len(speakers) != 2 {
		t.Fatalf("len(speakers) = %d, want 2", len(speakers))
	}
	var mi Speaker
	for _, sp := range speakers {
		if sp.UDN == "uuid:11111111-2222-3333-4444-555555555555" {
			mi = sp
		}
	}
	if mi.Name != "小爱音箱 Pro+" || !mi.Enabled || mi.Protocol != "upnp" {
		t.Fatalf("unexpected parsed speaker: %+v", mi)
	}

	off := false
	updated, err := PatchAirConnectXML(sample, DevicePatch{
		Protocol: "upnp",
		UDN:      "uuid:11111111-2222-3333-4444-555555555555",
		Name:     "卧室小米音箱",
		Enabled:  &off,
		Codec:    "flac",
		Latency:  "1200:2400",
	})
	if err != nil {
		t.Fatalf("patch failed: %v", err)
	}
	after := ParseAirConnectXML(updated, "upnp")
	var miAfter Speaker
	for _, sp := range after {
		if sp.UDN == "uuid:11111111-2222-3333-4444-555555555555" {
			miAfter = sp
		}
	}
	if miAfter.Name != "卧室小米音箱" || miAfter.Enabled || miAfter.Codec != "flac" || miAfter.Latency != "1200:2400" {
		t.Fatalf("patched speaker mismatch: %+v", miAfter)
	}
	// Ensure <common> and second device were preserved intact.
	if !strings.Contains(string(updated), "<common>") || !strings.Contains(string(updated), "客厅 Sonos+") {
		t.Fatalf("unrelated XML sections were modified:\n%s", string(updated))
	}
}
