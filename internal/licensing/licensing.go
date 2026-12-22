package licensing

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/ltjjsyl/moni/internal/model"
)

// FeatureKey identifies each of the 8 commercial entitlement rows in PRD §5.
type FeatureKey string

const (
	// Row 1: Monitored hosts (Free: max 1 enabled host; Pro: unlimited)
	FeatureMultiHost FeatureKey = "multi_host"
	// Row 2: Base hardware metrics — CPU/Mem/Load/Disk/Uptime (Free: yes; Pro: yes)
	FeatureBaseMetrics FeatureKey = "base_metrics"
	// Row 3: Basic offline & threshold notifications (Free: yes; Pro: yes)
	FeatureBasicAlerts FeatureKey = "basic_alerts"
	// Row 4: Background task monitoring (Free: max 1 process task; Pro: unlimited + docker/rule/probe + progress + history)
	FeatureAdvancedTasks FeatureKey = "advanced_tasks"
	// Row 5: GPU & Docker container views (Free: preview/locked; Pro: full unlock)
	FeatureGPUDockerViews FeatureKey = "gpu_docker_views"
	// Row 6: Log tail preview & custom quick commands w/ confirmation guardrail (Free: built-in read-only only; Pro: full unlock)
	FeatureLogTailAndActions FeatureKey = "log_tail_and_actions"
	// Row 7: Multi-level alert rules / cooldown / per-item mute / quiet hours / webhook / tag grouping (Free: basic toggles; Pro: full unlock)
	FeatureAdvancedAlertsAndGrouping FeatureKey = "advanced_alerts_and_grouping"
	// Row 8: Battery downclock, trend sparklines, compact/notch rotation, config import/export (Free: basic refresh presets; Pro: full unlock)
	FeaturePowerTrendsExport FeatureKey = "power_trends_export"
)

const (
	MaxFreeEnabledHosts = 1
	MaxFreeTasks        = 1

	licenseChecksumPrefix = "moni:pro:v1:"
)

var (
	segmentRe    = regexp.MustCompile(`^[A-Z0-9]{4}$`)
	licenseKeyRe = regexp.MustCompile(`^MONI-PRO-([A-Z0-9]{4})-([A-Z0-9]{4})-([0-9A-F]{4})$`)
)

type featureMeta struct {
	freeAllowed bool
	msgZH       string
	msgEN       string
}

var featureRegistry = map[FeatureKey]featureMeta{
	FeatureMultiHost: {
		freeAllowed: false,
		msgZH:       "免费版最多监控 1 台已启用主机，升级 Pro 解锁不限数量主机监控",
		msgEN:       "Free tier allows up to 1 enabled host; upgrade to Pro for unlimited hosts",
	},
	FeatureBaseMetrics: {
		freeAllowed: true,
		msgZH:       "基础硬件指标在免费版与 Pro 版均已解锁",
		msgEN:       "Base hardware metrics are available in both Free and Pro tiers",
	},
	FeatureBasicAlerts: {
		freeAllowed: true,
		msgZH:       "基础离线与阈值通知在免费版与 Pro 版均已解锁",
		msgEN:       "Basic offline and threshold alerts are available in both Free and Pro tiers",
	},
	FeatureAdvancedTasks: {
		freeAllowed: false,
		msgZH:       "免费版最多支持 1 个基础进程任务，升级 Pro 解锁不限数量任务及容器/规则/自定义探针与进度历史",
		msgEN:       "Free tier allows up to 1 basic process task; upgrade to Pro for unlimited tasks, Docker/rule/probe sources, progress bars, and history",
	},
	FeatureGPUDockerViews: {
		freeAllowed: false,
		msgZH:       "GPU 与 Docker 容器完整视图为 Pro 权益，请升级 Pro 解锁",
		msgEN:       "Full GPU and Docker container views require Pro; upgrade to Pro to unlock",
	},
	FeatureLogTailAndActions: {
		freeAllowed: false,
		msgZH:       "日志尾部预览与自定义快捷命令为 Pro 权益，免费版仅支持内置只读快捷动作",
		msgEN:       "Log tail preview and custom quick commands require Pro; Free tier includes built-in read-only actions only",
	},
	FeatureAdvancedAlertsAndGrouping: {
		freeAllowed: false,
		msgZH:       "多级告警冷却、单机/单任务静音、静音时段、Webhook 推送与标签分组为 Pro 权益",
		msgEN:       "Advanced alert rules, cooldown, per-item mute, quiet hours, webhook forwarding, and tag grouping require Pro",
	},
	FeaturePowerTrendsExport: {
		freeAllowed: false,
		msgZH:       "电池降频、迷你趋势图、紧凑菜单栏轮播与配置导入导出为 Pro 权益",
		msgEN:       "Battery downclocking, trend sparklines, menu bar rotation, and config import/export require Pro",
	},
}

// AllFeatures returns all 8 feature keys in PRD §5 matrix order.
func AllFeatures() []FeatureKey {
	return []FeatureKey{
		FeatureMultiHost,
		FeatureBaseMetrics,
		FeatureBasicAlerts,
		FeatureAdvancedTasks,
		FeatureGPUDockerViews,
		FeatureLogTailAndActions,
		FeatureAdvancedAlertsAndGrouping,
		FeaturePowerTrendsExport,
	}
}

func normalizeTier(tier model.LicenseTier) model.LicenseTier {
	if tier == model.LicenseTierPro {
		return model.LicenseTierPro
	}
	return model.LicenseTierFree
}

// CanUseFeature reports whether tier has access to feature.
func CanUseFeature(tier model.LicenseTier, feature FeatureKey) bool {
	meta, ok := featureRegistry[feature]
	if !ok {
		return false
	}
	if normalizeTier(tier) == model.LicenseTierPro {
		return true
	}
	return meta.freeAllowed
}

// RequireFeature returns nil if tier allows feature, or a structured *model.ProRequiredError.
func RequireFeature(tier model.LicenseTier, feature FeatureKey) error {
	if CanUseFeature(tier, feature) {
		return nil
	}
	meta, ok := featureRegistry[feature]
	if !ok {
		return model.NewProRequiredError(
			string(feature),
			fmt.Sprintf("功能 %s 需要 Pro 版本", feature),
			fmt.Sprintf("Feature %s requires Moni Pro", feature),
		)
	}
	return model.NewProRequiredError(string(feature), meta.msgZH, meta.msgEN)
}

// CheckHostLimit enforces Row 1: Free allows up to 1 enabled host; Pro allows unlimited.
func CheckHostLimit(tier model.LicenseTier, currentEnabledHosts int) error {
	if normalizeTier(tier) == model.LicenseTierPro {
		return nil
	}
	if currentEnabledHosts >= MaxFreeEnabledHosts {
		return RequireFeature(model.LicenseTierFree, FeatureMultiHost)
	}
	return nil
}

// CheckTaskSource enforces Row 4 source gating: Free allows only process tasks; Pro allows all 4 sources.
func CheckTaskSource(tier model.LicenseTier, sourceType model.TaskSourceType) error {
	if normalizeTier(tier) == model.LicenseTierPro {
		return nil
	}
	if sourceType == model.TaskSourceProcess {
		return nil
	}
	return RequireFeature(model.LicenseTierFree, FeatureAdvancedTasks)
}

// CheckTaskCreate enforces Row 4 count + source gating: Free allows max 1 process task; Pro is unlimited.
func CheckTaskCreate(tier model.LicenseTier, currentTaskCount int, sourceType model.TaskSourceType) error {
	if normalizeTier(tier) == model.LicenseTierPro {
		return nil
	}
	if err := CheckTaskSource(tier, sourceType); err != nil {
		return err
	}
	if currentTaskCount >= MaxFreeTasks {
		return RequireFeature(model.LicenseTierFree, FeatureAdvancedTasks)
	}
	return nil
}

// CheckGPUDockerView enforces Row 5.
func CheckGPUDockerView(tier model.LicenseTier) error {
	return RequireFeature(tier, FeatureGPUDockerViews)
}

// CheckLogTail enforces Row 6 (log tail preview).
func CheckLogTail(tier model.LicenseTier) error {
	return RequireFeature(tier, FeatureLogTailAndActions)
}

// CheckCustomQuickAction enforces Row 6 (custom quick commands).
func CheckCustomQuickAction(tier model.LicenseTier) error {
	return RequireFeature(tier, FeatureLogTailAndActions)
}

// CheckAdvancedAlerts enforces Row 7 (cooldown, per-item mute, quiet hours, webhook).
func CheckAdvancedAlerts(tier model.LicenseTier) error {
	return RequireFeature(tier, FeatureAdvancedAlertsAndGrouping)
}

// CheckTagGrouping enforces Row 7 (tag grouping).
func CheckTagGrouping(tier model.LicenseTier) error {
	return RequireFeature(tier, FeatureAdvancedAlertsAndGrouping)
}

// CheckPowerTrendsExport enforces Row 8 (battery downclock, trends, notch rotation, import/export).
func CheckPowerTrendsExport(tier model.LicenseTier) error {
	return RequireFeature(tier, FeaturePowerTrendsExport)
}

// BuildStatus builds the full model.LicenseStatus snapshot for API responses.
func BuildStatus(tier model.LicenseTier, keyMasked string) model.LicenseStatus {
	t := normalizeTier(tier)
	features := make(map[string]bool, len(featureRegistry))
	for _, fk := range AllFeatures() {
		features[string(fk)] = CanUseFeature(t, fk)
	}

	if t == model.LicenseTierPro {
		return model.LicenseStatus{
			Tier:      model.LicenseTierPro,
			KeyMasked: keyMasked,
			Activated: true,
			Limits: model.LicenseLimits{
				MaxHosts: -1,
				MaxTasks: -1,
				AllowedTaskSources: []model.TaskSourceType{
					model.TaskSourceProcess,
					model.TaskSourceDocker,
					model.TaskSourceRule,
					model.TaskSourceProbe,
				},
			},
			Features: features,
		}
	}

	return model.LicenseStatus{
		Tier:      model.LicenseTierFree,
		KeyMasked: "",
		Activated: false,
		Limits: model.LicenseLimits{
			MaxHosts:           MaxFreeEnabledHosts,
			MaxTasks:           MaxFreeTasks,
			AllowedTaskSources: []model.TaskSourceType{model.TaskSourceProcess},
		},
		Features: features,
	}
}

func computeChecksum(seg1, seg2 string) string {
	sum := sha256.Sum256([]byte(licenseChecksumPrefix + seg1 + "-" + seg2))
	return strings.ToUpper(hex.EncodeToString(sum[:2]))
}

// NormalizeKey trims whitespace and converts a license key to uppercase.
func NormalizeKey(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// ValidateLicenseKey verifies the MONI-PRO-XXXX-XXXX-CCCC format and constant-time SHA-256 checksum.
func ValidateLicenseKey(raw string) error {
	norm := NormalizeKey(raw)
	matches := licenseKeyRe.FindStringSubmatch(norm)
	if len(matches) != 4 {
		return model.NewLicenseInvalidError("expected format MONI-PRO-XXXX-XXXX-CCCC")
	}
	expected := computeChecksum(matches[1], matches[2])
	if subtle.ConstantTimeCompare([]byte(matches[3]), []byte(expected)) != 1 {
		return model.NewLicenseInvalidError("checksum mismatch")
	}
	return nil
}

// GenerateLicenseKey deterministically generates a valid MONI-PRO-XXXX-XXXX-CCCC key from seed.
func GenerateLicenseKey(seed string) string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sum := sha256.Sum256([]byte("moni:seed:v1:" + seed))
	var seg1, seg2 [4]byte
	for i := 0; i < 4; i++ {
		seg1[i] = alphabet[int(sum[i])%len(alphabet)]
		seg2[i] = alphabet[int(sum[i+4])%len(alphabet)]
	}
	s1, s2 := string(seg1[:]), string(seg2[:])
	return fmt.Sprintf("MONI-PRO-%s-%s-%s", s1, s2, computeChecksum(s1, s2))
}

// GenerateLicenseKeyFromSegments constructs a valid checksummed key from two 4-char alphanumeric segments.
func GenerateLicenseKeyFromSegments(seg1, seg2 string) (string, error) {
	s1 := strings.ToUpper(strings.TrimSpace(seg1))
	s2 := strings.ToUpper(strings.TrimSpace(seg2))
	if !segmentRe.MatchString(s1) || !segmentRe.MatchString(s2) {
		return "", model.NewLicenseInvalidError("segments must each be 4 uppercase alphanumeric characters")
	}
	return fmt.Sprintf("MONI-PRO-%s-%s-%s", s1, s2, computeChecksum(s1, s2)), nil
}

// MaskKey masks a valid license key as MONI-PRO-****-****-CCCC (returns "" if empty or invalid).
func MaskKey(raw string) string {
	if err := ValidateLicenseKey(raw); err != nil {
		return ""
	}
	norm := NormalizeKey(raw)
	matches := licenseKeyRe.FindStringSubmatch(norm)
	return fmt.Sprintf("MONI-PRO-****-****-%s", matches[3])
}

// Manager holds the active license tier and masked key in a thread-safe manner.
type Manager struct {
	mu        sync.RWMutex
	tier      model.LicenseTier
	keyMasked string
}

func NewManager(tier model.LicenseTier, keyMasked string) *Manager {
	t := normalizeTier(tier)
	if t == model.LicenseTierFree {
		keyMasked = ""
	}
	return &Manager{
		tier:      t,
		keyMasked: keyMasked,
	}
}

func (m *Manager) Tier() model.LicenseTier {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.tier
}

func (m *Manager) Status() model.LicenseStatus {
	m.mu.RLock()
	tier := m.tier
	masked := m.keyMasked
	m.mu.RUnlock()
	return BuildStatus(tier, masked)
}

// ActivateKey validates rawKey and upgrades the manager to Pro tier.
func (m *Manager) ActivateKey(rawKey string) (model.LicenseStatus, error) {
	if err := ValidateLicenseKey(rawKey); err != nil {
		return model.LicenseStatus{}, err
	}
	masked := MaskKey(rawKey)
	m.mu.Lock()
	m.tier = model.LicenseTierPro
	m.keyMasked = masked
	m.mu.Unlock()
	return BuildStatus(model.LicenseTierPro, masked), nil
}

// Activate is an alias for ActivateKey.
func (m *Manager) Activate(rawKey string) (model.LicenseStatus, error) {
	return m.ActivateKey(rawKey)
}

// Deactivate switches back to Free tier and clears the masked key.
func (m *Manager) Deactivate() model.LicenseStatus {
	m.mu.Lock()
	m.tier = model.LicenseTierFree
	m.keyMasked = ""
	m.mu.Unlock()
	return BuildStatus(model.LicenseTierFree, "")
}

// SetTier switches directly between free and pro tiers (e.g., Settings tier switcher).
func (m *Manager) SetTier(tier model.LicenseTier) (model.LicenseStatus, error) {
	if !tier.Valid() {
		return model.LicenseStatus{}, model.NewLicenseInvalidError(fmt.Sprintf("invalid license tier %q", tier))
	}
	m.mu.Lock()
	m.tier = tier
	if tier == model.LicenseTierFree {
		m.keyMasked = ""
	}
	masked := m.keyMasked
	m.mu.Unlock()
	return BuildStatus(tier, masked), nil
}

func (m *Manager) CanUseFeature(feature FeatureKey) bool {
	return CanUseFeature(m.Tier(), feature)
}

func (m *Manager) RequireFeature(feature FeatureKey) error {
	return RequireFeature(m.Tier(), feature)
}

func (m *Manager) CheckHostLimit(currentEnabledHosts int) error {
	return CheckHostLimit(m.Tier(), currentEnabledHosts)
}

func (m *Manager) CheckTaskCreate(currentTaskCount int, sourceType model.TaskSourceType) error {
	return CheckTaskCreate(m.Tier(), currentTaskCount, sourceType)
}

func (m *Manager) CheckTaskSource(sourceType model.TaskSourceType) error {
	return CheckTaskSource(m.Tier(), sourceType)
}

func (m *Manager) CheckGPUDockerView() error {
	return CheckGPUDockerView(m.Tier())
}

func (m *Manager) CheckLogTail() error {
	return CheckLogTail(m.Tier())
}

func (m *Manager) CheckCustomQuickAction() error {
	return CheckCustomQuickAction(m.Tier())
}

func (m *Manager) CheckAdvancedAlerts() error {
	return CheckAdvancedAlerts(m.Tier())
}

func (m *Manager) CheckTagGrouping() error {
	return CheckTagGrouping(m.Tier())
}

func (m *Manager) CheckPowerTrendsExport() error {
	return CheckPowerTrendsExport(m.Tier())
}
