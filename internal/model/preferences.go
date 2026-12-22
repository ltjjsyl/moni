package model

type MenuBarMode string

const (
	MenuBarModeIconOnly         MenuBarMode = "icon_only"
	MenuBarModeIconMetric       MenuBarMode = "icon_metric"
	MenuBarModeIconRunningTasks MenuBarMode = "icon_running_tasks"
)

func (m MenuBarMode) Valid() bool {
	return m == MenuBarModeIconOnly || m == MenuBarModeIconMetric || m == MenuBarModeIconRunningTasks
}

type MenuBarMetric string

const (
	MenuBarMetricMaxCPU     MenuBarMetric = "max_cpu"
	MenuBarMetricMaxLoad    MenuBarMetric = "max_load"
	MenuBarMetricPinnedHost MenuBarMetric = "pinned_host"
)

func (m MenuBarMetric) Valid() bool {
	return m == MenuBarMetricMaxCPU || m == MenuBarMetricMaxLoad || m == MenuBarMetricPinnedHost
}

type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

func (t ThemeMode) Valid() bool {
	return t == ThemeSystem || t == ThemeLight || t == ThemeDark
}

type Language string

const (
	LangZHCN Language = "zh-CN"
	LangENUS Language = "en-US"
)

func (l Language) Valid() bool {
	return l == LangZHCN || l == LangENUS
}

type TempUnit string

const (
	TempUnitC TempUnit = "C"
	TempUnitF TempUnit = "F"
)

func (u TempUnit) Valid() bool {
	return u == TempUnitC || u == TempUnitF
}

type CapacityUnit string

const (
	CapacityUnitGB  CapacityUnit = "GB"
	CapacityUnitGiB CapacityUnit = "GiB"
)

func (u CapacityUnit) Valid() bool {
	return u == CapacityUnitGB || u == CapacityUnitGiB
}

type RefreshPreset string

const (
	Refresh5s     RefreshPreset = "5s"
	Refresh15s    RefreshPreset = "15s"
	Refresh30s    RefreshPreset = "30s"
	Refresh60s    RefreshPreset = "60s"
	RefreshManual RefreshPreset = "manual"
)

func (r RefreshPreset) Valid() bool {
	switch r {
	case Refresh5s, Refresh15s, Refresh30s, Refresh60s, RefreshManual:
		return true
	}
	return false
}

func (r RefreshPreset) IntervalSec() int {
	switch r {
	case Refresh5s:
		return 5
	case Refresh15s:
		return 15
	case Refresh30s:
		return 30
	case Refresh60s:
		return 60
	default:
		return 0 // manual
	}
}

type LicenseTier string

const (
	LicenseTierFree LicenseTier = "free"
	LicenseTierPro  LicenseTier = "pro"
)

func (t LicenseTier) Valid() bool {
	return t == LicenseTierFree || t == LicenseTierPro
}

// Preferences matches PROJECT.md §2 Preferences 1:1.
type Preferences struct {
	MenuBarMode            MenuBarMode   `json:"menu_bar_mode"`
	MenuBarMetric          MenuBarMetric `json:"menu_bar_metric"`
	MenuBarCompact         bool          `json:"menu_bar_compact"`
	MenuBarShowUnit        bool          `json:"menu_bar_show_unit"`
	MenuBarRotate          bool          `json:"menu_bar_rotate"`
	MenuBarRotateSec       int           `json:"menu_bar_rotate_sec"`
	HideDockIcon           bool          `json:"hide_dock_icon"`
	LaunchAtLogin          bool          `json:"launch_at_login"`
	Theme                  ThemeMode     `json:"theme"`
	Language               Language      `json:"language"`
	TempUnit               TempUnit      `json:"temp_unit"`
	CapacityUnit           CapacityUnit  `json:"capacity_unit"`
	RefreshPreset          RefreshPreset `json:"refresh_preset"`
	BatteryDownclock       bool          `json:"battery_downclock"`
	PopoverAdaptiveRefresh bool          `json:"popover_adaptive_refresh"`
	HistoryRetentionMin    int           `json:"history_retention_min"`
	WakeGraceSec           int           `json:"wake_grace_sec"`
	OnboardingCompleted    bool          `json:"onboarding_completed"`
	LicenseTier            LicenseTier   `json:"license_tier"`
	LicenseKeyMasked       string        `json:"license_key_masked"`
}
