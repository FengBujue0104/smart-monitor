package health

import (
	"math"
	"strings"
	"testing"

	"smonitor/smart"
)

func TestATACompositeRawDoesNotTriggerReadErrorWarning(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{
		ID: 0x01, Raw: 123456, Value: 100, Thresh: 51,
	}}}
	if got := Evaluate([]smart.Disk{d}); len(got) != 0 {
		t.Fatalf("unexpected warning for healthy normalized read error rate: %+v", got)
	}
}

func TestATAReadErrorUsesNormalizedThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{
		ID: 0x01, Raw: 123456, Value: 50, Thresh: 51,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Warning {
		t.Fatalf("expected normalized threshold warning: %+v", got)
	}
}

func TestATAAlternateTemperatureAttributesUseTemperatureThresholds(t *testing.T) {
	for _, id := range []int{0xB9, 0xBE, 0xC2} {
		d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{ID: id, Raw: 61}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "61°C" {
			t.Fatalf("attribute 0x%02X should create critical temperature violation: %+v", id, got)
		}
	}
}

// 低温盘：raw 低字节按 signed char 解析（smartmontools 约定），-8°C
// 不得被无符号解析成 248°C 而误报 critical。
func TestATANegativeTemperatureDoesNotAlert(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{ID: 0xC2, Raw: 0xF8}}}
	if got := Evaluate([]smart.Disk{d}); len(got) != 0 {
		t.Fatalf("negative temperature must not alert: %+v", got)
	}
}

func TestATAYMTCF3UsesTemperatureThresholdsOnlyForYMTC(t *testing.T) {
	ymtc := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "ZHITAI TiPlus5000", Attrs: []smart.Attr{{ID: 0xF3, Raw: 61}}}
	got := Evaluate([]smart.Disk{ymtc})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "61°C" {
		t.Fatalf("YMTC F3 should create a critical temperature violation: %+v", got)
	}

	intel := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Intel SSD DC S3500", Attrs: []smart.Attr{{ID: 0xF3, Raw: 61}}}
	if got := Evaluate([]smart.Disk{intel}); len(got) != 0 {
		t.Fatalf("non-YMTC F3 must not be treated as temperature: %+v", got)
	}
}

func TestATACommandTimeoutWarnsOnlyAfterTenEvents(t *testing.T) {
	for _, test := range []struct {
		raw  uint64
		want int
	}{
		{raw: 1, want: 0},
		{raw: 10, want: 0},
		{raw: 11, want: 1},
	} {
		d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{ID: 0xBC, Raw: test.raw}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != test.want {
			t.Fatalf("Command_Timeout raw=%d: got %d violations, want %d (%+v)", test.raw, len(got), test.want, got)
		}
	}
}

func TestWDBlueSA510MediaWearoutUsesCrystalDiskInfoLifeRule(t *testing.T) {
	for _, test := range []struct {
		raw      uint64
		want     int
		severity Severity
		current  string
	}{
		{raw: 0x0200, want: 0}, // 98% remaining, as in the exported report.
		{raw: 0x3200, want: 0}, // 50% remaining: user rule is below 50%.
		{raw: 0x3300, want: 1, severity: Critical, current: "49% (remaining)"},
		{raw: 0x5F00, want: 1, severity: Critical, current: "5% (remaining)"},
		{raw: 0x6400, want: 1, severity: Critical, current: "0% (remaining)"},
	} {
		d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "WD Blue SA510 2.5 500GB SSD", Attrs: []smart.Attr{{ID: 0xE6, Raw: test.raw}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != test.want {
			t.Fatalf("E6 raw=0x%X: got %d violations, want %d (%+v)", test.raw, len(got), test.want, got)
		}
		if test.want > 0 && (got[0].Severity != test.severity || got[0].Current != test.current) {
			t.Fatalf("E6 raw=0x%X: got %+v", test.raw, got[0])
		}
	}

	generic := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Generic SSD", Attrs: []smart.Attr{{ID: 0xE6, Raw: 0x6400}}}
	if got := Evaluate([]smart.Disk{generic}); len(got) != 0 {
		t.Fatalf("generic E6 must not use WD life rule: %+v", got)
	}
}

func TestSamsungSATASSDB1UsesRemainingLifeRule(t *testing.T) {
	for _, test := range []struct {
		value    int
		want     int
		severity Severity
	}{
		{value: 97, want: 0},
		{value: 50, want: 0},
		{value: 49, want: 1, severity: Critical},
		{value: 5, want: 1, severity: Critical},
		{value: 0, want: 1, severity: Critical},
	} {
		d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Samsung SSD 870 EVO 1TB", Attrs: []smart.Attr{{ID: 0xB1, Value: test.value}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != test.want || (test.want > 0 && got[0].Severity != test.severity) {
			t.Fatalf("Samsung B1 value=%d: got %+v", test.value, got)
		}
	}

	hdd := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "SAMSUNG HD502HJ", Attrs: []smart.Attr{{ID: 0xB1, Value: 0}}}
	if got := Evaluate([]smart.Disk{hdd}); len(got) != 0 {
		t.Fatalf("Samsung HDD B1 must not use SSD life rule: %+v", got)
	}
}

func TestSKHynixRawLifeProfilesUseCrystalDiskInfoThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "HFS128G32TND-3110A", Attrs: []smart.Attr{{ID: 0xE9, Raw: 95, Value: 100}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("unexpected SK hynix low-life warning: %+v", got)
	}
}

func TestSanDiskE6LifeUsesCrystalDiskInfoThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "SanDisk SSD PLUS 480GB", Attrs: []smart.Attr{{ID: 0xE6, Raw: 0x5F00}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("unexpected SanDisk low-life warning: %+v", got)
	}
}

func TestMicronCALifeUsesCrystalDiskInfoThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Micron M600 SATA 256GB", Attrs: []smart.Attr{{ID: 0xCA, Value: 5}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("unexpected Micron CA low-life warning: %+v", got)
	}
}

func TestMicronCALifeDoesNotDuplicateDeviceThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Micron M600 SATA 256GB", Attrs: []smart.Attr{{
		ID: 0xCA, Name: "SSD_Life_Left", Value: 5, Thresh: 10, Flags: 1,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("CA remaining-life violation = %+v, want one critical", got)
	}
}

// E6 与 E7 一样有厂牌“剩余寿命”语义（SanDisk/WD 的 E6）。专属规则接管时
// generic 设备阈值不得再报一条，否则同一条属性会双报。
func TestSanDiskE6LifeDoesNotDuplicateDeviceThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "SanDisk SSD PLUS 480GB", Attrs: []smart.Attr{{
		ID: 0xE6, Name: "Media_Wearout_Indicator", Raw: 0x3300, Value: 49, Thresh: 49, Flags: 1,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "49% (remaining)" {
		t.Fatalf("E6 remaining-life violation = %+v, want exactly one critical", got)
	}
}

// 未知厂商的 E9 寿命字段：0% 是明确的耗尽状态，必须 critical
// （旧代码 `Value > 0` 会漏掉这个最坏情形）。
func TestUnknownVendorE9ZeroValueIsCritical(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Generic SSD", Attrs: []smart.Attr{{ID: 0xE9, Value: 0}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "0% (remaining)" {
		t.Fatalf("unknown-vendor E9 at 0%% remaining = %+v, want one critical", got)
	}
}

func TestUnknownVendorE9LowValueIsWarning(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Generic SSD", Attrs: []smart.Attr{{ID: 0xE9, Value: 49}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Warning || got[0].Current != "49% (remaining)" {
		t.Fatalf("unknown-vendor E9 at 49%% = %+v, want one warning", got)
	}
}

func TestUnknownVendorE8ZeroValueIsCritical(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Generic SSD", Attrs: []smart.Attr{{ID: 0xE8, Value: 0}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "0%" {
		t.Fatalf("unknown-vendor E8 at 0 = %+v, want one critical", got)
	}
}

// KIOXIA 0xAD 是剩余寿命字段（剩余=Value-100，Value 100~200 映射 0%~100%）。
// 旧代码 0xAD 分支从不调用 model-scoped 寿命规则，KIOXIA 寿命告警从未生效；
// 且 kioxiaRemainingHealth 用 `life > 0` 漏掉 0% 耗尽。
func TestKioxiaADLifeFollowsRemainingLifeRule(t *testing.T) {
	for _, test := range []struct {
		value    int
		want     int
		severity Severity
		current  string
	}{
		{value: 196, want: 0},                                  // 96% remaining（真盘报告值）
		{value: 151, want: 0},                                  // 51% remaining
		{value: 149, want: 1, severity: Critical, current: "49% (remaining)"},
		{value: 100, want: 1, severity: Critical, current: "0% (remaining)"},
	} {
		d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "KIOXIA-EXCERIA SATA SSD", Attrs: []smart.Attr{{ID: 0xAD, Value: test.value}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != test.want {
			t.Fatalf("KIOXIA AD value=%d: got %d violations, want %d (%+v)", test.value, len(got), test.want, got)
		}
		if test.want > 0 && (got[0].Severity != test.severity || got[0].Current != test.current) {
			t.Fatalf("KIOXIA AD value=%d: got %+v", test.value, got[0])
		}
	}

	// 非 KIOXIA 的 0xAD（无剩余寿命语义）不受影响：仅按设备阈值报磨损。
	wdc := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "WDC WD10EZEX-00BN5A0", Attrs: []smart.Attr{{ID: 0xAD, Value: 10, Thresh: 10, Flags: 0x0002}}}
	got := Evaluate([]smart.Disk{wdc})
	if len(got) != 1 || got[0].Severity != Warning || got[0].Current != "10" {
		t.Fatalf("non-KIOXIA AD must keep the threshold rule: %+v", got)
	}
}

func TestPlextorE8LifeUsesModelScopedRule(t *testing.T) {
	plextor := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "PLEXTOR PX-256M5Pro", Attrs: []smart.Attr{{ID: 0xE8, Value: 5}}}
	got := Evaluate([]smart.Disk{plextor})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("Plextor E8 low-life warning = %+v", got)
	}
	intelDC := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "INTEL SSDSCKHB480G7", Attrs: []smart.Attr{{ID: 0xCA, Value: 0}}}
	got = Evaluate([]smart.Disk{intelDC})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "0% (remaining)" {
		t.Fatalf("Intel DC CA end-of-life = %+v", got)
	}
}

func TestSiliconMotionCVCCALifeUsesModelScopedRule(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "CVC-128G SATA SSD", Attrs: []smart.Attr{{ID: 0xCA, Value: 5}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("CVC CA low-life warning = %+v", got)
	}
}

func TestSsstcE7LifeUsesModelScopedRule(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "CV8-8E256-HP", Attrs: []smart.Attr{{ID: 0xE7, Value: 5, Thresh: 10, Flags: 1}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("SSSTC E7 low-life warning = %+v", got)
	}
}

func TestApacerE7LifeUsesModelScopedRule(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Apacer AS340 480GB", Attrs: []smart.Attr{{ID: 0xE7, Value: 0}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "0% (remaining)" {
		t.Fatalf("Apacer E7 end-of-life = %+v", got)
	}
}

func TestRecadataE7LifeUsesModelScopedRule(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "RECADATA RS1 512GB", Attrs: []smart.Attr{{ID: 0xE7, Value: 5}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("RECADATA E7 low-life = %+v", got)
	}
}

func TestCorsairVoyagerGTXE7LifeUsesModelScopedRule(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Model: "Corsair Voyager GTX 128GB", Attrs: []smart.Attr{{ID: 0xE7, Value: 5}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Current != "5% (remaining)" {
		t.Fatalf("Corsair E7 low-life = %+v", got)
	}
}

// TestCrystalDiskInfoExportedHealthyDisksRemainHealthy is a regression fixture
// transcribed from CrystalDiskInfo_20260718090515.txt. CrystalDiskInfo reports
// KIOXIA-EXCERIA at 96% and WD Blue SA510 at 98%, both in good condition.
func TestCrystalDiskInfoExportedHealthyDisksRemainHealthy(t *testing.T) {
	disks := []smart.Disk{
		{
			Index: 1, Kind: smart.KindATA, Model: "KIOXIA-EXCERIA SATA SSD",
			Attrs: []smart.Attr{
				{ID: 0x09, Raw: 30870, Value: 100, Thresh: 0},
				{ID: 0xA9, Raw: 0, Value: 100, Thresh: 10},
				{ID: 0xAD, Raw: 0, Value: 196, Thresh: 0},
				{ID: 0xC2, Raw: 0x002C00130022, Value: 66, Thresh: 20},
				{ID: 0xF1, Raw: 0x060F8A, Value: 100, Thresh: 0},
			},
		},
		{
			Index: 2, Kind: smart.KindATA, Model: "WD Blue SA510 2.5 500GB SSD",
			Attrs: []smart.Attr{
				{ID: 0x05, Raw: 0, Value: 100, Thresh: 10},
				{ID: 0xAD, Raw: 13, Value: 100, Thresh: 5},
				{ID: 0xB8, Raw: 0, Value: 100, Thresh: 97},
				{ID: 0xBB, Raw: 0, Value: 100, Thresh: 0},
				{ID: 0xBC, Raw: 1, Value: 100, Thresh: 0},
				{ID: 0xC2, Raw: 0x002800140023, Value: 100, Thresh: 14},
				{ID: 0xE6, Raw: 0x025000560250, Value: 100, Thresh: 0},
				{ID: 0xE8, Raw: 93, Value: 100, Thresh: 4},
				{ID: 0xE9, Raw: 5928, Value: 100, Thresh: 0},
				{ID: 0xF1, Raw: 12153, Value: 253, Thresh: 0},
				{ID: 0xF2, Raw: 13631, Value: 253, Thresh: 0},
			},
		},
	}
	if got := Evaluate(disks); len(got) != 0 {
		t.Fatalf("CrystalDiskInfo-good disks must not produce violations: %+v", got)
	}
}

func TestATAOverallSMARTFailureCreatesCriticalViolation(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, SmartStatusKnown: true, SmartStatusPassed: false}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].AttrID != 0 || got[0].Severity != Critical || got[0].AttrName != "SMART_Overall_Health" {
		t.Fatalf("expected overall SMART failure violation: %+v", got)
	}
}

func TestATAUnknownOverallSMARTStatusDoesNotCreateViolation(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, SmartStatusKnown: false, SmartStatusPassed: false}
	if got := Evaluate([]smart.Disk{d}); len(got) != 0 {
		t.Fatalf("unexpected violation for unknown overall status: %+v", got)
	}
}

func TestNVMeOverallSMARTFailureCreatesCriticalViolation(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, SmartStatusKnown: true, SmartStatusPassed: false}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].AttrID != 0 || got[0].Severity != Critical || got[0].AttrName != "SMART_Overall_Health" {
		t.Fatalf("expected NVMe overall SMART failure violation: %+v", got)
	}
}

func TestInvalidATASMARTChecksumCreatesWarning(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, SMARTChecksumKnown: true, SMARTChecksumValid: false}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].AttrID != -1 || got[0].Severity != Warning || got[0].AttrName != "SMART_Data_Checksum" {
		t.Fatalf("expected SMART checksum warning: %+v", got)
	}
}

func TestInvalidATASMARTChecksumSuppressesUntrustedAttributeViolations(t *testing.T) {
	d := smart.Disk{
		Index: 0, Kind: smart.KindATA, SMARTChecksumKnown: true, SMARTChecksumValid: false,
		Attrs: []smart.Attr{{ID: 0x05, Name: "Reallocated_Sector_Ct", Raw: 1}},
	}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].AttrID != -1 || got[0].Severity != Warning {
		t.Fatalf("corrupt SMART data should only produce integrity warning: %+v", got)
	}
}

func TestInvalidATASMARTThresholdChecksumCreatesWarning(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, SMARTThresholdChecksumKnown: true, SMARTThresholdChecksumValid: false}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].AttrID != -2 || got[0].Severity != Warning || got[0].AttrName != "SMART_Threshold_Checksum" {
		t.Fatalf("expected SMART threshold checksum warning: %+v", got)
	}
}

func TestGenericATAThresholdUsesPreFailSeverity(t *testing.T) {
	tests := []struct {
		name  string
		flags uint16
		want  Severity
	}{
		{name: "pre-fail", flags: 0x0001, want: Critical},
		{name: "old-age", flags: 0x0002, want: Warning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{
				ID: 0xAA, Name: "Vendor_Health_Metric", Flags: tt.flags, Value: 10, Thresh: 10,
			}}}
			got := Evaluate([]smart.Disk{d})
			if len(got) != 1 || got[0].Severity != tt.want || got[0].Current != "10" || got[0].Limit != "> 10" {
				t.Fatalf("unexpected generic threshold violation: %+v", got)
			}
		})
	}
}

func TestDedicatedATAThresholdDoesNotCreateDuplicateGenericViolation(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindATA, Attrs: []smart.Attr{{
		ID: 0x01, Flags: 0x0001, Value: 10, Thresh: 10,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Warning {
		t.Fatalf("expected only dedicated read-error warning: %+v", got)
	}
}

func TestNVMePercentageUsedFollowsUserRemainingLifeRule(t *testing.T) {
	// 用户要求：剩余寿命低于 50% 即红色告警。
	// Percentage Used <= 50（剩余 >= 50%）不告警；> 50 告警 critical。
	for _, value := range []uint64{30, 50} {
		d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
			ID: smart.NVMePercentUsed, Raw: value,
		}}}
		if got := Evaluate([]smart.Disk{d}); len(got) != 0 {
			t.Fatalf("unexpected warning at %d%% used: %+v", value, got)
		}
	}
	for _, value := range []uint64{51, 80, 100} {
		d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
			ID: smart.NVMePercentUsed, Raw: value,
		}}}
		got := Evaluate([]smart.Disk{d})
		if len(got) != 1 || got[0].Severity != Critical {
			t.Fatalf("expected critical at %d%% used: %+v", value, got)
		}
	}
}

func TestNVMeSpareUsesDeviceThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{
		{ID: smart.NVMeAvailableSpare, Raw: 8},
		{ID: smart.NVMeAvailSpareThresh, Raw: 10},
	}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical {
		t.Fatalf("expected spare threshold failure: %+v", got)
	}
}

func TestNVMeTemperatureSensorDoesNotUseCompositeThreshold(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
		ID: smart.NVMeTemperatureSensor1, Name: "Temperature_Sensor_1_Kelvin", Raw: 334,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 0 {
		t.Fatalf("per-sensor temperature must not create a composite-temperature violation: %+v", got)
	}
}

func TestNVMeControllerTemperatureThresholdsOverrideGenericFallback(t *testing.T) {
	d := smart.Disk{
		Index: 0, Kind: smart.KindNVMe,
		NVMeWarningTempThresholdK:  333, // 60°C
		NVMeCriticalTempThresholdK: 343, // 70°C
		Attrs:                      []smart.Attr{{ID: smart.NVMeTemperature, Name: "Temperature_Kelvin", Raw: 334}},
	}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Warning || got[0].Current != "61°C" || got[0].Limit != "< 60°C" {
		t.Fatalf("unexpected controller-threshold warning: %+v", got)
	}
	d.Attrs[0].Raw = 343
	got = Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || got[0].Limit != "< 70°C" {
		t.Fatalf("unexpected controller-threshold critical: %+v", got)
	}
}

func TestNVMeCriticalWarningIsFormattedAsHex(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
		ID: smart.NVMeCriticalWarning, Raw: 0x10,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Current != "0x10 (易失性缓存备份设备故障)" {
		t.Fatalf("unexpected critical warning: %+v", got)
	}
}

func TestNVMeCriticalWarningTextExplainsMixedAndUnknownBits(t *testing.T) {
	got := nvmeCriticalWarningText(0x8B)
	want := "0x8b (可用备用空间低于阈值；温度超过临界阈值；控制器已进入只读模式；未知保留位 0x80)"
	if got != want {
		t.Fatalf("critical warning text = %q, want %q", got, want)
	}
}

func TestNVMeEnduranceGroupCriticalWarningCreatesViolation(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
		ID: smart.NVMeEnduranceGroupCriticalWarning, Raw: 0x04,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Severity != Critical || !strings.Contains(got[0].Current, "可靠性已降级") {
		t.Fatalf("unexpected endurance-group warning: %+v", got)
	}
}

func TestNVMeCountersDoNotOverflowWhenReported(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
		ID: smart.NVMeMediaErrors, Raw: math.MaxUint64,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Current != "18446744073709551615" {
		t.Fatalf("unexpected media error count: %+v", got)
	}
}

func TestNVMeMediaErrorsWithNonZeroHighHalfAreCritical(t *testing.T) {
	d := smart.Disk{Index: 0, Kind: smart.KindNVMe, Attrs: []smart.Attr{{
		ID: smart.NVMeMediaErrors, Raw: 0, RawHigh: 1,
	}}}
	got := Evaluate([]smart.Disk{d})
	if len(got) != 1 || got[0].Current != "0x00000000000000010000000000000000" {
		t.Fatalf("unexpected 128-bit media error violation: %+v", got)
	}
}
