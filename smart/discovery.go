package smart

import (
	"fmt"
	"log"
)

// DiscoverWithFallback applies the same compatibility strategy to every scan:
// native IOCTL first, then WMI for controllers that do not expose SMART over
// the direct path (commonly some USB, RAID, and policy-restricted devices).
//
// Successfully collected native data always remains authoritative. WMI only
// fills an empty/corrupt ATA result or restores a disk omitted by IOCTL.
func DiscoverWithFallback() ([]Disk, error) {
	primary, err := Discover()
	if err != nil || len(primary) == 0 {
		disks, err := DiscoverWMI()
		logDiscoverySummary(disks, err)
		return disks, err
	}

	fallback, wmiErr := DiscoverWMI()
	if wmiErr != nil {
		logDiscoverySummary(primary, nil)
		return primary, nil
	}
	merged := MergeFallbackDisks(primary, fallback)
	logDiscoverySummary(merged, nil)
	return merged, nil
}

// logDiscoverySummary 把每块盘的关键诊断信息落到 smonitor.log：用户远程
// 反馈“盘显示未读取”时，日志里要有盘清单与读取路径可供排查。
func logDiscoverySummary(disks []Disk, err error) {
	if err != nil {
		log.Printf("[scan] failed: %v", err)
		return
	}
	log.Printf("[scan] %d disk(s)", len(disks))
	for _, d := range disks {
		line := fmt.Sprintf("[disk%d] kind=%s attrs=%d transport=%q model=%q",
			d.Index, d.Kind, len(d.Attrs), d.SMARTTransport, d.Model)
		if d.SMARTReadError != "" {
			line += " readError=" + d.SMARTReadError
		}
		if d.SMARTChecksumKnown && !d.SMARTChecksumValid {
			line += " dataChecksum=INVALID"
		}
		if d.SMARTThresholdChecksumKnown && !d.SMARTThresholdChecksumValid {
			line += " thresholdChecksum=INVALID"
		}
		log.Print(line)
	}
}

// MergeFallbackDisks combines a native scan and the WMI fallback without
// overwriting valid native readings. It is exported so the GUI and startup
// paths can share the exact same safety rules.
func MergeFallbackDisks(primary, fallback []Disk) []Disk {
	byIndex := make(map[int]Disk, len(fallback))
	for _, d := range fallback {
		byIndex[d.Index] = d
	}
	seen := make(map[int]bool, len(primary))
	result := make([]Disk, 0, len(primary)+len(fallback))
	for _, d := range primary {
		seen[d.Index] = true
		if f, ok := byIndex[d.Index]; ok {
			// A USB NVMe bridge may be exposed as ATA/SCSI by the native
			// descriptor while WMI retains the NVMe model identity. If native
			// probing obtained no attributes, prefer that safer classification.
			if len(d.Attrs) == 0 && d.Kind != f.Kind && f.Kind == KindNVMe {
				d.Kind = KindNVMe
				d.SMARTTransport = f.SMARTTransport
				d.SMARTReadError = f.SMARTReadError
			}
			if f.Kind != d.Kind {
				result = append(result, d)
				continue
			}
			primaryCorrupt := d.Kind == KindATA && d.SMARTChecksumKnown && !d.SMARTChecksumValid
			fallbackCanReplace := len(d.Attrs) == 0 || (primaryCorrupt && f.SMARTChecksumKnown && f.SMARTChecksumValid)
			if fallbackCanReplace && len(f.Attrs) > 0 {
				d.Attrs = f.Attrs
				d.SMARTTransport = f.SMARTTransport
				d.SMARTReadError = f.SMARTReadError
				if f.SMARTChecksumKnown {
					d.SMARTChecksumKnown = true
					d.SMARTChecksumValid = f.SMARTChecksumValid
				}
			}
			if !d.SmartStatusKnown && f.SmartStatusKnown {
				d.SmartStatusKnown = true
				d.SmartStatusPassed = f.SmartStatusPassed
			}
		}
		result = append(result, d)
	}
	for _, d := range fallback {
		if !seen[d.Index] {
			result = append(result, d)
		}
	}
	return result
}
