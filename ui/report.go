package ui

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
	"smonitor/health"
	"smonitor/smart"
)

// ReportWin 主报表窗口
type ReportWin struct {
	*walk.MainWindow
	disks           []smart.Disk
	violations      []health.Violation
	tv              *walk.TableView
	banner          *walk.Label
	stampLbl        *walk.Label
	copyBtn         *walk.PushButton
	copyFullBtn     *walk.PushButton
	saveBtn         *walk.PushButton
	simBtn          *walk.PushButton
	rescanBtn       *walk.PushButton
	rescanning      bool
	simulated       bool // 当前表格是模拟数据：复制/保存必须加标记，防止当真实结果反馈
	closed          bool // 窗口已关闭：扫描完成回调不得再触碰已销毁的控件
	lastHadCritical bool // 上次是否已有严重告警，用于“新出现严重告警”时蜂鸣一次
}

type discoveryResult struct {
	disks []smart.Disk
	err   error
}

func discoverAsync(discover func() ([]smart.Disk, error)) <-chan discoveryResult {
	result := make(chan discoveryResult, 1)
	go func() {
		// 扫描 goroutine 内的 panic 必须在发送结果前转成 error，否则调用方
		// 会永久阻塞在 <-result（windowsgui 构建无控制台，表现为“点重新扫描
		// 程序没反应”）。WMI 底层（go-ole）偶发 panic，这里兜底。
		defer func() {
			if r := recover(); r != nil {
				result <- discoveryResult{disks: nil, err: fmt.Errorf("扫描过程中发生异常: %v", r)}
			}
		}()
		disks, err := discover()
		result <- discoveryResult{disks: disks, err: err}
	}()
	return result
}

// RunReportWithStatus displays an initial operational status in the main
// window. It is used for startup failures so the application never needs a
// blocking alert dialog to tell the user what happened.
func RunReportWithStatus(disks []smart.Disk, violations []health.Violation, status string) error {
	rw := &ReportWin{disks: disks, violations: violations}
	model := &reportModel{disks: disks, violations: violations}
	if _, err := createReportWindow(rw, model, status); err != nil {
		return err
	}
	rw.Run()
	return nil
}

// RunReportWithScan shows the window immediately with a "scanning" banner and
// runs the disk scan in the background, so the UI never sits frozen for the
// few seconds a USB/RAID probe can take. The scan result fills the report via
// the same rescan path (first scan is just the initial rescan).
func RunReportWithScan(discover func() ([]smart.Disk, error)) error {
	rw := &ReportWin{}
	model := &reportModel{}
	if _, err := createReportWindow(rw, model, "正在扫描磁盘，请稍候…"); err != nil {
		return err
	}
	rw.rescanWith(discover)
	rw.Run()
	return nil
}

// createReportWindow builds the main report window with the given banner
// status and returns the populated ReportWin. Shared by the synchronous
// report and the asynchronous scan entry points.
func createReportWindow(rw *ReportWin, model *reportModel, status string) (*ReportWin, error) {
	bannerText, bannerColor := reportBanner(rw.disks, rw.violations, status)
	// 初始/错误提示阶段（status 非空）标题保持中性；数据就绪后由
	// setReportData 切换为健康状态标题。
	initialTitle := "S.M.A.R.T 健康检查报告"
	if status == "" {
		initialTitle = reportTitle(rw.violations)
	}

	err := MainWindow{
		AssignTo: &rw.MainWindow,
		Title:    initialTitle,
		// 11 列总宽约 1270px，默认窗口放大到能一屏容纳，避免用户横向滚动。
		MinSize: Size{Width: 900, Height: 560},
		Size:    Size{Width: 1320, Height: 700},
		Layout:  VBox{Margins: Margins{Left: 8, Top: 8, Right: 8, Bottom: 8}},
		Children: []Widget{
			Label{
				AssignTo:  &rw.banner,
				Text:      bannerText,
				Font:      Font{Family: "微软雅黑", PointSize: 11},
				TextColor: bannerColor,
			},
			Label{
				AssignTo:  &rw.stampLbl,
				Text:      rw.stampText(),
				Font:      Font{Family: "微软雅黑", PointSize: 10},
				TextColor: walk.RGB(0x44, 0x44, 0x44),
			},
			TableView{
				AssignTo:            &rw.tv,
				AlternatingRowBG:    true,
				ColumnsOrderable:    true,
				MultiSelection:      false,
				Model:               model,
				MinSize:             Size{Width: 400, Height: 400},
				LastColumnStretched: true,
				Columns: []TableViewColumn{
					{Title: "磁盘", Width: 200},
					{Title: "类型", Width: 50},
					{Title: "属性ID", Width: 60},
					{Title: "标志", Width: 70},
					{Title: "属性名", Width: 200},
					{Title: "含义", Width: 260},
					{Title: "Raw值", Width: 150},
					{Title: "当前值", Width: 80},
					{Title: "最差", Width: 60},
					{Title: "阈值", Width: 60},
					{Title: "状态", Width: 80},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{
						AssignTo:  &rw.copyBtn,
						Text:      "复制异常条目",
						MinSize:   Size{Width: 140, Height: 30},
						OnClicked: func() { rw.copyReport() },
					},
					PushButton{
						AssignTo:  &rw.copyFullBtn,
						Text:      "复制完整报告",
						MinSize:   Size{Width: 130, Height: 30},
						OnClicked: func() { rw.copyFullReport() },
					},
					PushButton{
						AssignTo:  &rw.saveBtn,
						Text:      "另存为文件…",
						MinSize:   Size{Width: 110, Height: 30},
						OnClicked: func() { rw.saveReportToFile() },
					},
					PushButton{
						AssignTo:  &rw.simBtn,
						Text:      "模拟异常验证",
						MinSize:   Size{Width: 120, Height: 30},
						OnClicked: func() { rw.simulateFailures() },
					},
					PushButton{
						AssignTo:  &rw.rescanBtn,
						Text:      "重新扫描",
						MinSize:   Size{Width: 100, Height: 30},
						OnClicked: func() { rw.rescan() },
					},
					PushButton{
						Text:      "退出",
						MinSize:   Size{Width: 80, Height: 30},
						OnClicked: func() { rw.Close() },
					},
					HSpacer{},
				},
			},
		},
	}.Create()

	if err != nil {
		return nil, err
	}
	// 记录窗口关闭：扫描完成回调（通过 Synchronize 在 UI 线程执行）若在
	// 窗口销毁后触碰控件会导致崩溃，必须放弃刷新。
	rw.Closing().Attach(func(_ *bool, _ walk.CloseReason) {
		rw.closed = true
	})
	return rw, nil
}

func reportBanner(disks []smart.Disk, violations []health.Violation, status string) (string, walk.Color) {
	if status != "" {
		// 初始/错误提示：只显示状态文本，不附加“未发现磁盘”等会误导的噪音行。
		return status, walk.RGB(0xB0, 0x60, 0x00)
	}
	return alertBannerText(disks, violations), alertBannerColor(disks, violations)
}

// stampText 生成“检测时间”行。每次扫描（含重新扫描）都应刷新，
// 否则挂机后看到的是旧的检测时间，误判数据新鲜度。版本号让真机反馈
// 能对应到具体构建。
func (rw *ReportWin) stampText() string {
	return fmt.Sprintf("检测时间: %s | 主机: %s | 版本: %s | 注：厂商只为少数关键属性设置阈值（与 CrystalDiskInfo 一致），其余条目按 Raw/Value 动态判断",
		time.Now().Format("2006-01-02 15:04:05"), hostName(), Version)
}

// ===== 表格模型 =====

type reportModel struct {
	disks          []smart.Disk
	violations     []health.Violation
	rows           []reportRow
	built          bool
	sortCol        int
	sortOrder      walk.SortOrder
	sortChangedPub walk.EventPublisher
	rowsReset      walk.Event
	rowChanged     walk.IntEvent
	rowsChanged    walk.IntRangeEvent
	rowsInserted   walk.IntRangeEvent
	rowsRemoved    walk.IntRangeEvent
}

type reportRow struct {
	disk     string
	kind     string
	id       int
	flags    string
	name     string
	meaning  string
	raw      string
	current  string
	worst    string
	limit    string
	status   string
	severity string
}

func (m *reportModel) build() {
	if m.built {
		return
	}
	vmap := map[[2]int]string{}
	for _, v := range m.violations {
		k := [2]int{v.DiskIndex, v.AttrID}
		if v.Severity == "critical" {
			vmap[k] = "critical"
		} else if vmap[k] != "critical" {
			vmap[k] = "warning"
		}
	}
	for _, d := range m.disks {
		dname := fmt.Sprintf("PhysicalDrive%d  %s", d.Index, diskSummary(d))
		for _, v := range m.violations {
			if v.DiskIndex != d.Index || v.AttrID > 0 {
				continue
			}
			m.rows = append(m.rows, reportRow{
				disk:     dname,
				kind:     string(d.Kind),
				id:       v.AttrID,
				flags:    "-",
				name:     v.AttrName,
				raw:      "-",
				current:  v.Current,
				worst:    "-",
				limit:    v.Limit,
				status:   statusForSeverity(v.Severity),
				severity: v.Severity,
			})
		}
		if len(d.Attrs) == 0 {
			name, status := "SMART 数据未读取", "未读取"
			if d.Kind == smart.KindUnknown {
				name, status = "SMART 不适用", "不适用"
			}
			current := "-"
			if d.SMARTReadError != "" {
				current = d.SMARTReadError
			}
			m.rows = append(m.rows, reportRow{
				disk:     dname,
				kind:     string(d.Kind),
				id:       -1,
				flags:    "-",
				name:     name,
				raw:      "-",
				current:  current,
				worst:    "-",
				limit:    "-",
				status:   status,
				severity: "unknown",
			})
			continue
		}
		for _, a := range d.Attrs {
			k := [2]int{d.Index, a.ID}
			sev := vmap[k]
			r := reportRow{
				disk:     dname,
				kind:     string(d.Kind),
				id:       a.ID,
				flags:    attrFlagsStr(a),
				name:     a.Name,
				meaning:  smart.AttrMeaning(d.Model, a),
				raw:      attrRawStrForModel(d.Model, a),
				current:  attrCurrentStr(a),
				worst:    attrWorstStr(a),
				limit:    threshStr(a.Thresh),
				severity: sev,
			}
			r.status = statusForSeverity(sev)
			m.rows = append(m.rows, r)
		}
	}
	if m.sortCol >= 0 {
		m.sortRows(m.sortCol, m.sortOrder)
	}
	m.built = true
}

func statusForSeverity(severity string) string {
	switch severity {
	case "critical":
		return "严重"
	case "warning":
		return "警告"
	default:
		return "正常"
	}
}

func (m *reportModel) RowCount() int {
	m.build()
	return len(m.rows)
}

// ===== walk.Sorter：表头点击排序 =====
// walk 在 LVN_COLUMNCLICK 时自动调用（ColumnSortable 通过才触发）。
// Sort 内部重建行序后必须 publish SortChanged，walk 才会重绘并画排序箭头。

func (m *reportModel) ColumnSortable(col int) bool {
	return col >= 0
}

func (m *reportModel) Sort(col int, order walk.SortOrder) error {
	m.sortCol = col
	m.sortOrder = order
	m.built = false // 强制按新排序重建行
	m.build()
	m.sortChangedPub.Publish()
	return nil
}

func (m *reportModel) SortChanged() *walk.Event { return m.sortChangedPub.Event() }
func (m *reportModel) SortedColumn() int        { return m.sortCol }
func (m *reportModel) SortOrder() walk.SortOrder {
	return m.sortOrder
}

// sortRows 对已构建的行按列排序。数值列（属性ID/当前值/最差）可解析为整数时
// 按数值比较，其余按字符串比较；无法解析的行（"-" 等）稳定排在数值行之后。
func (m *reportModel) sortRows(col int, order walk.SortOrder) {
	asc := order == walk.SortAscending
	sort.SliceStable(m.rows, func(i, j int) bool {
		a, b := sortKey(m.rows[i], col), sortKey(m.rows[j], col)
		if a.numeric && b.numeric {
			if asc {
				return a.num < b.num
			}
			return a.num > b.num
		}
		if asc {
			return a.str < b.str
		}
		return a.str > b.str
	})
}

type sortKeyVal struct {
	numeric bool
	num     int64
	str     string
}

func sortKey(r reportRow, col int) sortKeyVal {
	var s string
	switch col {
	case 0:
		s = r.disk
	case 1:
		s = r.kind
	case 2:
		if r.id < 0 {
			return sortKeyVal{str: "\x7F", numeric: false} // 诊断行排最后
		}
		return sortKeyVal{numeric: true, num: int64(r.id)}
	case 3:
		s = r.flags
	case 4:
		s = r.name
	case 5:
		s = r.meaning
	case 6:
		s = r.raw
	case 7:
		s = r.current
	case 8:
		s = r.worst
	case 9:
		s = r.limit
	case 10:
		s = r.status
	default:
		s = ""
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
		return sortKeyVal{numeric: true, num: v}
	}
	return sortKeyVal{str: s}
}

// 事件必须在模型整个生命周期内保持同一实例。TableView 更换模型时会从
// 旧事件解绑；若每次返回新事件，Walk 会因解绑空处理器列表而发生 panic。
func (m *reportModel) RowsReset() *walk.Event            { return &m.rowsReset }
func (m *reportModel) RowChanged() *walk.IntEvent        { return &m.rowChanged }
func (m *reportModel) RowsChanged() *walk.IntRangeEvent  { return &m.rowsChanged }
func (m *reportModel) RowsInserted() *walk.IntRangeEvent { return &m.rowsInserted }
func (m *reportModel) RowsRemoved() *walk.IntRangeEvent  { return &m.rowsRemoved }

func (m *reportModel) Value(row, col int) interface{} {
	m.build()
	if row < 0 || row >= len(m.rows) {
		return ""
	}
	r := m.rows[row]
	switch col {
	case 0:
		return r.disk
	case 1:
		return r.kind
	case 2:
		if r.id < 0 {
			return "-"
		}
		return fmt.Sprintf("0x%02X", r.id)
	case 3:
		return r.flags
	case 4:
		return r.name
	case 5:
		return r.meaning
	case 6:
		return r.raw
	case 7:
		return r.current
	case 8:
		return r.worst
	case 9:
		return r.limit
	case 10:
		return r.status
	}
	return ""
}

func (m *reportModel) StyleCell(c *walk.CellStyle) {
	m.build()
	if c.Row() < 0 || c.Row() >= len(m.rows) {
		return
	}
	// 状态由文字承载，颜色只做克制的字色区分，不铺整行糖果色背景——
	// 保留 walk 默认的交替行斑马纹，红/黄/绿整行涂色会让表格像交通灯。
	r := m.rows[c.Row()]
	switch r.severity {
	case "critical":
		c.TextColor = walk.RGB(0xB0, 0x20, 0x20) // 暗红，可读且不刺眼
	case "warning":
		c.TextColor = walk.RGB(0x9A, 0x60, 0x00) // 暗琥珀
	case "unknown":
		c.TextColor = walk.RGB(0x70, 0x70, 0x70) // 中性灰
	default:
		c.TextColor = walk.RGB(0x2F, 0x6B, 0x3A) // 灰绿（正常态，非饱和绿）
	}
}

func attrRawStr(a smart.Attr) string {
	if a.Kind == "nvme" {
		switch a.ID {
		case smart.NVMeCriticalWarning, smart.NVMeEnduranceGroupCriticalWarning:
			return fmt.Sprintf("0x%02X", a.Raw)
		case smart.NVMeTemperature, smart.NVMeWarningCompositeTempThreshold, smart.NVMeCriticalCompositeTempThreshold:
			if a.Raw == 0 {
				return "N/A"
			}
			return fmt.Sprintf("%d°C", int(a.Raw)-273)
		case smart.NVMeAvailableSpare, smart.NVMeAvailSpareThresh, smart.NVMePercentUsed:
			return fmt.Sprintf("%d%%", a.Raw)
		case smart.NVMeDataUnitsRead, smart.NVMeDataUnitsWritten:
			units := float64(a.Raw) + float64(a.RawHigh)*18446744073709551616.0
			if a.RawHigh == 0 {
				return fmt.Sprintf("%.2f TB (%d units)", units*512000.0/1e12, a.Raw)
			}
			return fmt.Sprintf("%.2f TB (0x%016X%016X units)", units*512000.0/1e12, a.RawHigh, a.Raw)
		case smart.NVMePowerOnHours:
			return nvmeCounterStr(a) + " h"
		case smart.NVMeWarningTempTime, smart.NVMeCriticalTempTime:
			return fmt.Sprintf("%d min", a.Raw)
		case smart.NVMeMediaErrors, smart.NVMePowerCycles, smart.NVMeUnsafeShutdowns, smart.NVMeErrorInfoEntries:
			return nvmeCounterStr(a)
		}
		if a.ID >= smart.NVMeTemperatureSensor1 && a.ID <= smart.NVMeTemperatureSensor8 {
			if a.Raw == 0 {
				return "N/A"
			}
			return fmt.Sprintf("%d°C", int(a.Raw)-273)
		}
	}
	if a.ID == 0xC2 || a.ID == 0xB9 || a.ID == 0xBE {
		return ataTempDisplayStr(a.Raw)
	}
	if a.ID == 0x09 {
		// 部分老盘把分钟数放在 0x09 raw 的字节 2-3（smartmontools 需 -v 9,minutes
		// 显式指定）。自动检测不安全：通电 >65535 小时的正常盘也会占用这些字节，
		// 会把小时误判成分钟。在没有厂商确认前一律按小时显示。
		return fmt.Sprintf("%d h", a.Raw)
	}
	if a.ID == 0x0C {
		return fmt.Sprintf("%d", a.Raw)
	}
	return fmt.Sprintf("%d", a.Raw)
}

// ataTempDisplayStr 格式化 ATA 温度属性的 raw。raw 低字节是当前温度，
// 按 smartmontools 的约定以 signed char 解析（低温盘会报负值，无符号解析
// 会显示 232°C 这类荒谬值）；字节 1/2 是厂牌特定的 min/max（仅当数值自洽时
// 才展开）。KIOXIA 等布局不同的盘只显示当前温度。
func ataTempDisplayStr(raw uint64) string {
	current := int(int8(raw & 0xFF))
	minimum := int(int8((raw >> 8) & 0xFF))
	maximum := int(int8((raw >> 16) & 0xFF))
	if minimum > 0 && maximum > 0 && minimum <= current && current <= maximum {
		return fmt.Sprintf("%d°C (min %d°C, max %d°C)", current, minimum, maximum)
	}
	return fmt.Sprintf("%d°C", current)
}

// attrRawStrForModel applies only the vendor/unit mappings verified against
// CrystalDiskInfo reports. Unknown models retain the generic raw display.
func attrRawStrForModel(model string, a smart.Attr) string {
	if a.Kind == "ata" {
		if smart.ATATemperatureAttributeForModel(model, a.ID) {
			return ataTempDisplayStr(a.Raw)
		}
		if unit, ok := smart.ATACounterUnitForModel(model, a.ID); ok {
			switch unit {
			case smart.ATACounterUnit512B:
				return fmt.Sprintf("%.2f GiB (%d × 512 B)", float64(a.Raw)/(2*1024*1024), a.Raw)
			case smart.ATACounterUnit1MB:
				return fmt.Sprintf("%d GB (%d × 1 MB)", a.Raw/1024, a.Raw)
			case smart.ATACounterUnit32MB:
				return fmt.Sprintf("%d GB (%d × 32 MB)", a.Raw/32, a.Raw)
			case smart.ATACounterUnitGB:
				return fmt.Sprintf("%d GB", a.Raw)
			}
		}
	}
	return attrRawStr(a)
}

func nvmeCounterStr(a smart.Attr) string {
	if a.RawHigh == 0 {
		return fmt.Sprintf("%d", a.Raw)
	}
	return fmt.Sprintf("0x%016X%016X", a.RawHigh, a.Raw)
}

func diskSummary(d smart.Disk) string {
	summary := d.Model
	if d.SizeGB > 0 {
		summary = fmt.Sprintf("%s (%.0f GB)", summary, d.SizeGB)
	}
	if life, ok := smart.ATAHealthPercentForModel(d.Model, d.Attrs); ok {
		summary = fmt.Sprintf("%s (健康度 %d%%)", summary, life)
	}
	if d.SMARTTransport != "" {
		summary += " [" + d.SMARTTransport + "]"
	}
	if profile := smart.ATAVendorProfileName(d.Model); profile != "" {
		summary += " [" + profile + "]"
	}
	if len(d.Attrs) == 0 {
		if d.Kind == smart.KindUnknown {
			return summary + " [SMART不适用]"
		}
		return summary + " [SMART未读取]"
	}
	if d.SmartStatusKnown {
		if d.SmartStatusPassed {
			if hasInvalidATASMARTChecksum(d) {
				return summary + " [SMART通过/校验和异常]"
			}
			return summary + " [SMART通过]"
		}
		return summary + " [SMART失败]"
	}
	if hasInvalidATASMARTChecksum(d) {
		return summary + " [SMART校验和异常]"
	}
	return summary + " [SMART数据已读取]"
}

func smartStatusText(d smart.Disk) string {
	if !d.SmartStatusKnown {
		return "未知"
	}
	if d.SmartStatusPassed {
		return "通过"
	}
	return "失败"
}

func smartChecksumText(d smart.Disk) string {
	if !d.SMARTChecksumKnown {
		return "未知"
	}
	if d.SMARTChecksumValid {
		return "有效"
	}
	return "异常"
}

func smartThresholdChecksumText(d smart.Disk) string {
	if !d.SMARTThresholdChecksumKnown {
		return "未知"
	}
	if d.SMARTThresholdChecksumValid {
		return "有效"
	}
	return "异常"
}

func hasInvalidATASMARTChecksum(d smart.Disk) bool {
	return (d.SMARTChecksumKnown && !d.SMARTChecksumValid) ||
		(d.SMARTThresholdChecksumKnown && !d.SMARTThresholdChecksumValid)
}

func attrCurrentStr(a smart.Attr) string {
	if a.Kind == "nvme" {
		return "-"
	}
	return fmt.Sprintf("%d", a.Value)
}

func attrFlagsStr(a smart.Attr) string {
	if a.Kind == "nvme" {
		return "-"
	}
	return fmt.Sprintf("0x%04X", a.Flags)
}

func attrWorstStr(a smart.Attr) string {
	if a.Kind == "nvme" {
		return "-"
	}
	return fmt.Sprintf("%d", a.Worst)
}

func threshStr(t int) string {
	if t == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", t)
}

// ===== 告警条 =====

func unreadSMARTCount(disks []smart.Disk) int {
	count := 0
	for _, d := range disks {
		if isSMARTApplicable(d) && len(d.Attrs) == 0 {
			count++
		}
	}
	return count
}

// banner 折叠：违规/未读明细可能非常多（几十块盘×多条违规），全列出会把
// 表格挤出窗口。超出上限的行折叠为一句提示，完整列表在表格与复制报表中。
const (
	maxBannerViolationLines = 6
	maxBannerUnreadLines    = 3
)

func unreadSMARTDetails(disks []smart.Disk) []string {
	var details []string
	for _, d := range disks {
		if !isSMARTApplicable(d) || len(d.Attrs) != 0 || d.SMARTReadError == "" {
			continue
		}
		reason := []rune(d.SMARTReadError)
		if len(reason) > 120 {
			reason = append(reason[:119], '…')
		}
		details = append(details, fmt.Sprintf("  Disk%d: %s", d.Index, string(reason)))
	}
	if len(details) > maxBannerUnreadLines {
		extra := len(details) - maxBannerUnreadLines
		details = details[:maxBannerUnreadLines]
		details = append(details, fmt.Sprintf("  …及另外 %d 块磁盘，详见下方表格", extra))
	}
	return details
}

func smartApplicableCount(disks []smart.Disk) int {
	count := 0
	for _, d := range disks {
		if isSMARTApplicable(d) {
			count++
		}
	}
	return count
}

func isSMARTApplicable(d smart.Disk) bool {
	return d.Kind != smart.KindUnknown
}

func alertBannerText(disks []smart.Disk, vs []health.Violation) string {
	if len(vs) == 0 {
		if unread := unreadSMARTCount(disks); unread > 0 {
			lines := []string{fmt.Sprintf("%d 块磁盘未读取到 SMART 数据，无法得出完整健康结论", unread)}
			return strings.Join(append(lines, unreadSMARTDetails(disks)...), "\n")
		}
		if smartApplicableCount(disks) == 0 {
			return "未发现支持 SMART 的物理磁盘"
		}
		return "所有监测的 SMART 指标均处于安全范围"
	}
	var lines []string
	shown, extra := 0, 0
	for _, v := range vs {
		if shown >= maxBannerViolationLines {
			extra++
			continue
		}
		mark := "警告"
		if v.Severity == "critical" {
			mark = "严重"
		}
		lines = append(lines, fmt.Sprintf("  [%s] [Disk%d] %s: %s (阈值 %s)",
			mark, v.DiskIndex, v.AttrName, v.Current, v.Limit))
		shown++
	}
	if extra > 0 {
		lines = append(lines, fmt.Sprintf("  …及另外 %d 项异常，详见下方表格", extra))
	}
	if unread := unreadSMARTCount(disks); unread > 0 {
		lines = append(lines, fmt.Sprintf("  %d 块磁盘未读取到 SMART 数据", unread))
		lines = append(lines, unreadSMARTDetails(disks)...)
	}
	return strings.Join(lines, "\n")
}

func alertBannerColor(disks []smart.Disk, vs []health.Violation) walk.Color {
	if len(vs) > 0 {
		return walk.RGB(0x7A, 0x00, 0x00)
	}
	if unreadSMARTCount(disks) > 0 {
		return walk.RGB(0xB0, 0x60, 0x00)
	}
	if smartApplicableCount(disks) == 0 {
		return walk.RGB(0x44, 0x44, 0x44)
	}
	return walk.RGB(0x1B, 0x7A, 0x2F)
}

// ===== 行为 =====

// simReportHeader 加在模拟数据导出物的头部，防止把演示内容当真实检测结果
// 复制/保存去反馈。
const simReportHeader = "【模拟数据】以下为界面验证用的模拟内容，并非真实硬盘检测结果。\n"

func withSimHeader(content string, simulated bool) string {
	if simulated {
		return simReportHeader + content
	}
	return content
}

func (rw *ReportWin) copyReport() {
	// 扫描未完成时 disks 仍为空，复制会得到“未检测到异常”的假结论；
	// 按钮已在扫描期间禁用，这里再加一层防御。
	if rw.disks == nil {
		rw.showStatus("扫描尚未完成，请稍候再复制。", walk.RGB(0xB0, 0x60, 0x00))
		return
	}
	rpt := withSimHeader(buildExceptionReport(rw.disks, rw.violations), rw.simulated)
	if err := WriteText(rpt); err != nil {
		rw.showStatus("复制失败："+err.Error(), walk.RGB(0xB0, 0x20, 0x20))
		return
	}
	message := "异常条目已复制到剪贴板，可直接粘贴到反馈表格。"
	if rw.simulated {
		message = "模拟数据已复制（内容带【模拟数据】标记，不会与真实结果混淆）。"
	} else if len(rw.violations) == 0 {
		message = "当前未发现异常，已复制状态提示。"
	}
	rw.showStatus(message, walk.RGB(0x1B, 0x7A, 0x2F))
}

// copyFullReport 复制包含全部磁盘与属性的完整文本报表（适合留存快照）。
func (rw *ReportWin) copyFullReport() {
	if rw.disks == nil {
		rw.showStatus("扫描尚未完成，请稍候再复制。", walk.RGB(0xB0, 0x60, 0x00))
		return
	}
	rpt := withSimHeader(buildTextReport(rw.disks, rw.violations), rw.simulated)
	if err := WriteText(rpt); err != nil {
		rw.showStatus("复制失败："+err.Error(), walk.RGB(0xB0, 0x20, 0x20))
		return
	}
	rw.showStatus("完整报告已复制到剪贴板。", walk.RGB(0x1B, 0x7A, 0x2F))
}

// saveReportToFile 把完整文本报表另存为 UTF-8 文件（带 BOM，记事本直接可读）。
func (rw *ReportWin) saveReportToFile() {
	if rw.disks == nil {
		rw.showStatus("扫描尚未完成，请稍候再保存。", walk.RGB(0xB0, 0x60, 0x00))
		return
	}
	rpt := withSimHeader(buildTextReport(rw.disks, rw.violations), rw.simulated)
	dlg := new(walk.FileDialog)
	dlg.Title = "保存 S.M.A.R.T 报告"
	dlg.Filter = "文本文件 (*.txt)|*.txt|所有文件 (*.*)|*.*"
	dlg.FilePath = fmt.Sprintf("smonitor_%s.txt", time.Now().Format("20060102_150405"))
	accepted, err := dlg.ShowSave(rw)
	if err != nil || !accepted {
		return // 用户取消
	}
	// UTF-8 BOM：Windows 记事本按 BOM 识别编码，避免中文乱码。
	data := append([]byte{0xEF, 0xBB, 0xBF}, []byte(rpt)...)
	if err := os.WriteFile(dlg.FilePath, data, 0644); err != nil {
		rw.showStatus("保存失败："+err.Error(), walk.RGB(0xB0, 0x20, 0x20))
		return
	}
	rw.showStatus("已保存到 "+dlg.FilePath, walk.RGB(0x1B, 0x7A, 0x2F))
}

func (rw *ReportWin) rescan() {
	rw.rescanWith(smart.DiscoverWithFallback)
}

// rescanWith runs a disk scan in the background and refreshes the report.
// It is shared by the "重新扫描" button and the initial startup scan, so a
// duplicate invocation is rejected by the rescanning flag in both cases.
func (rw *ReportWin) rescanWith(discover func() ([]smart.Disk, error)) {
	if rw.rescanning {
		return
	}
	rw.rescanning = true
	rw.setActionsEnabled(false)
	rw.showStatus("正在扫描磁盘，请稍候…", walk.RGB(0xB0, 0x60, 0x00))

	// SMART IOCTL and WMI probing can take noticeable time on USB/RAID
	// controllers. Keep that work outside Walk's UI thread, then marshal only
	// the model replacement back to the window.
	result := discoverAsync(discover)
	go func() {
		outcome := <-result
		// 兜底：discoverAsync 已把扫描 goroutine 的 panic 转成 error；
		// 这里的 recover 只保护本 goroutine 后续的 UI 更新代码。
		defer func() {
			if r := recover(); r != nil {
				rw.Synchronize(func() {
					if rw.closed {
						return
					}
					rw.rescanning = false
					rw.setActionsEnabled(true)
					rw.showStatus("扫描异常："+fmt.Sprintf("%v", r), walk.RGB(0xB0, 0x20, 0x20))
				})
			}
		}()
		rw.Synchronize(func() {
			if rw.closed {
				return
			}
			rw.rescanning = false
			rw.setActionsEnabled(true)
			switch {
			case outcome.err != nil:
				rw.showStatus("扫描失败："+outcome.err.Error(), walk.RGB(0xB0, 0x20, 0x20))
			case len(outcome.disks) == 0:
				rw.showStatus("未找到任何物理磁盘。", walk.RGB(0xB0, 0x60, 0x00))
			default:
				rw.simulated = false
				if err := rw.setReportData(outcome.disks); err != nil {
					rw.showStatus("刷新失败："+err.Error(), walk.RGB(0xB0, 0x20, 0x20))
				}
			}
		})
	}()
}

func (rw *ReportWin) simulateFailures() {
	if err := rw.setReportData(SimulatedFailureDisks()); err != nil {
		rw.showStatus("模拟失败："+err.Error(), walk.RGB(0xB0, 0x20, 0x20))
		return
	}
	rw.simulated = true
	rw.showStatus("模拟异常验证（仅内存数据；点击“重新扫描”恢复真实磁盘）", walk.RGB(0xB0, 0x60, 0x00))
}

// showStatus 将操作结果直接写入主窗口横幅，避免模态对话框阻塞界面。
// 首次扫描完成前 rw.disks 为空，此时不拼接告警行（否则会显示误导性的
// “未发现支持 SMART 的物理磁盘”）。
func (rw *ReportWin) showStatus(message string, color walk.Color) {
	if rw.banner == nil {
		return
	}
	text := message
	if rw.disks != nil {
		text += "\n" + alertBannerText(rw.disks, rw.violations)
	}
	_ = rw.banner.SetText(text)
	rw.banner.SetTextColor(color)
}

// setActionsEnabled 在扫描期间禁用所有操作按钮。扫描未完成时“复制异常条目”
// 会复制出“未检测到异常”的假结论，“重新扫描”/“模拟异常验证”也不该并发触发。
func (rw *ReportWin) setActionsEnabled(enabled bool) {
	for _, b := range []*walk.PushButton{rw.copyBtn, rw.copyFullBtn, rw.saveBtn, rw.simBtn, rw.rescanBtn} {
		if b != nil {
			b.SetEnabled(enabled)
		}
	}
}

// reportTitle 生成随健康状态变化的窗口标题，让任务栏也能看出是否有严重告警。
// 状态用文字而非 emoji 表达（emoji 在不同字号/主题下渲染不一，且装饰性过强）。
func reportTitle(vs []health.Violation) string {
	critical, warnings := 0, 0
	for _, v := range vs {
		if v.Severity == health.Critical {
			critical++
		} else {
			warnings++
		}
	}
	switch {
	case critical > 0:
		return fmt.Sprintf("S.M.A.R.T 健康检查报告 — %d 项严重告警", critical)
	case warnings > 0:
		return fmt.Sprintf("S.M.A.R.T 健康检查报告 — %d 项警告", warnings)
	default:
		return "S.M.A.R.T 健康检查报告"
	}
}

func (rw *ReportWin) setReportData(disks []smart.Disk) error {
	rw.disks = disks
	rw.violations = health.Evaluate(disks)
	if rw.banner != nil {
		if err := rw.banner.SetText(alertBannerText(disks, rw.violations)); err != nil {
			return err
		}
		rw.banner.SetTextColor(alertBannerColor(disks, rw.violations))
	}
	if rw.stampLbl != nil {
		if err := rw.stampLbl.SetText(rw.stampText()); err != nil {
			return err
		}
	}
	if rw.tv != nil {
		if err := rw.tv.SetModel(&reportModel{disks: disks, violations: rw.violations}); err != nil {
			return err
		}
	}
	// 标题随健康状态更新；状态从“无严重”变为“有严重”时蜂鸣一次提醒。
	title := reportTitle(rw.violations)
	if rw.MainWindow != nil {
		if err := rw.SetTitle(title); err != nil {
			return err
		}
	}
	hasCritical := false
	for _, v := range rw.violations {
		if v.Severity == health.Critical {
			hasCritical = true
			break
		}
	}
	if hasCritical && !rw.lastHadCritical {
		alertBeep()
	}
	rw.lastHadCritical = hasCritical
	return nil
}

func hostName() string {
	const MAX = 256
	b := make([]uint16, MAX)
	n := uint32(MAX)
	if err := windows.GetComputerName(&b[0], &n); err != nil {
		return "unknown"
	}
	return strings.ToLower(windows.UTF16ToString(b[:n]))
}
