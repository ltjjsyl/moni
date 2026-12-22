package model

import "fmt"

// ErrorCode identifies structured, bilingual errors returned by Moni subsystems and APIs.
type ErrorCode string

const (
	// SSH / Auth / Network errors (H3, P8, EC2)
	ErrAuthFailed        ErrorCode = "ERR_AUTH_FAILED"
	ErrHostKeyMismatch   ErrorCode = "ERR_HOST_KEY_MISMATCH"
	ErrHostKeyUnknown    ErrorCode = "ERR_HOST_KEY_UNKNOWN"
	ErrKeyPermissions    ErrorCode = "ERR_KEY_PERMISSIONS"
	ErrKeyInvalid        ErrorCode = "ERR_KEY_INVALID"
	ErrAgentUnavailable  ErrorCode = "ERR_AGENT_UNAVAILABLE"
	ErrConnectionTimeout ErrorCode = "ERR_CONNECTION_TIMEOUT"
	ErrConnectionRefused ErrorCode = "ERR_CONNECTION_REFUSED"
	ErrHostUnreachable   ErrorCode = "ERR_HOST_UNREACHABLE"
	ErrLocalOffline      ErrorCode = "ERR_LOCAL_OFFLINE"

	// Remote execution / capability / safety errors (EC3, EC4, EC5, Q3)
	ErrPermissionDenied     ErrorCode = "ERR_PERMISSION_DENIED"
	ErrCommandTimeout       ErrorCode = "ERR_COMMAND_TIMEOUT"
	ErrOutputTruncated      ErrorCode = "ERR_OUTPUT_TRUNCATED"
	ErrConfirmationRequired ErrorCode = "ERR_CONFIRMATION_REQUIRED"
	ErrDockerUnavailable    ErrorCode = "ERR_DOCKER_UNAVAILABLE"
	ErrUnsupportedFeature   ErrorCode = "ERR_UNSUPPORTED_FEATURE"

	// Vault errors
	ErrVaultLocked        ErrorCode = "ERR_VAULT_LOCKED"
	ErrVaultDecryptFailed ErrorCode = "ERR_VAULT_DECRYPT_FAILED"
	ErrVaultCorrupt       ErrorCode = "ERR_VAULT_CORRUPT"
	ErrCredentialNotFound ErrorCode = "ERR_CREDENTIAL_NOT_FOUND"

	// Config / Validation / Resource errors
	ErrConfigInvalid         ErrorCode = "ERR_CONFIG_INVALID"
	ErrConfigSecretForbidden ErrorCode = "ERR_CONFIG_SECRET_FORBIDDEN"
	ErrConfigImportInvalid   ErrorCode = "ERR_CONFIG_IMPORT_INVALID"
	ErrNotFound              ErrorCode = "ERR_NOT_FOUND"
	ErrConflict              ErrorCode = "ERR_CONFLICT"

	// Licensing errors
	ErrLicenseInvalid ErrorCode = "ERR_LICENSE_INVALID"
)

// TypedError matches PROJECT.md HostRuntimeState.error contract verbatim.
type TypedError struct {
	Code      ErrorCode `json:"code"`
	MessageZH string    `json:"message_zh"`
	MessageEN string    `json:"message_en"`
	HintZH    string    `json:"hint_zh"`
	HintEN    string    `json:"hint_en"`
	Detail    string    `json:"detail,omitempty"`
}

func (e *TypedError) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.MessageEN, e.Detail)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.MessageEN)
}

func NewTypedError(code ErrorCode, msgZH, msgEN, hintZH, hintEN string) *TypedError {
	return &TypedError{
		Code:      code,
		MessageZH: msgZH,
		MessageEN: msgEN,
		HintZH:    hintZH,
		HintEN:    hintEN,
	}
}

func (e *TypedError) WithDetail(detail string) *TypedError {
	if e == nil {
		return nil
	}
	cp := *e
	cp.Detail = detail
	return &cp
}

func NewAuthFailedError(detail string) *TypedError {
	return NewTypedError(
		ErrAuthFailed,
		"SSH 认证失败，凭据被远端主机拒绝",
		"SSH authentication failed; credentials were rejected by the remote host",
		"请检查用户名、密钥文件、口令或密码是否正确，并确认远端 authorized_keys 配置",
		"Verify username, SSH key, passphrase, or password, and check remote authorized_keys",
	).WithDetail(detail)
}

func NewHostKeyMismatchError(host, detail string) *TypedError {
	return NewTypedError(
		ErrHostKeyMismatch,
		fmt.Sprintf("主机 %s 的 SSH 指纹已变更，存在中间人风险", host),
		fmt.Sprintf("SSH host key mismatch for %s; host fingerprint has changed", host),
		"请确认服务器是否重装过系统；如确认安全，请更新本地 known_hosts 中的指纹记录",
		"Verify whether the server was rebuilt; if trusted, update its entry in known_hosts",
	).WithDetail(detail)
}

func NewHostKeyUnknownError(host string) *TypedError {
	return NewTypedError(
		ErrHostKeyUnknown,
		fmt.Sprintf("主机 %s 的 SSH 指纹未知（严格校验模式）", host),
		fmt.Sprintf("Unknown SSH host key for %s under strict host key policy", host),
		"请先将该主机指纹加入 known_hosts，或将主机指纹策略切换为首次信任（TOFU）",
		"Add this host key to known_hosts or switch host key policy to Trust-On-First-Use (TOFU)",
	)
}

func NewKeyPermissionsError(path, perm string) *TypedError {
	return NewTypedError(
		ErrKeyPermissions,
		fmt.Sprintf("私钥文件权限过宽（当前 %s）：%s", perm, path),
		fmt.Sprintf("Private key file permissions are too open (%s): %s", perm, path),
		fmt.Sprintf("请执行 chmod 600 %s 收紧私钥文件权限后重试", path),
		fmt.Sprintf("Run chmod 600 %s to restrict key permissions and retry", path),
	)
}

func NewKeyInvalidError(detail string) *TypedError {
	return NewTypedError(
		ErrKeyInvalid,
		"SSH 私钥格式无效或口令不正确",
		"SSH private key is invalid or passphrase is incorrect",
		"请确认私钥为有效的 OpenSSH/PEM 格式，如私钥已加密请填写正确口令",
		"Ensure the key is a valid OpenSSH/PEM private key and supply the correct passphrase if encrypted",
	).WithDetail(detail)
}

func NewAgentUnavailableError(detail string) *TypedError {
	return NewTypedError(
		ErrAgentUnavailable,
		"系统 SSH Agent 不可用或未加载密钥",
		"System SSH agent is unavailable or has no keys loaded",
		"请确认 ssh-agent 正在运行并通过 ssh-add 加载密钥，或改用指定密钥文件认证",
		"Ensure ssh-agent is running with keys loaded via ssh-add, or switch to key file authentication",
	).WithDetail(detail)
}

func NewConnectionTimeoutError(host string, timeoutSec int) *TypedError {
	return NewTypedError(
		ErrConnectionTimeout,
		fmt.Sprintf("连接主机 %s 超时（%d 秒）", host, timeoutSec),
		fmt.Sprintf("Connection to host %s timed out after %ds", host, timeoutSec),
		"请检查主机地址、端口、防火墙策略或 VPN 连接状态",
		"Check hostname, port, firewall rules, or VPN connectivity",
	)
}

func NewConnectionRefusedError(host string, port int) *TypedError {
	return NewTypedError(
		ErrConnectionRefused,
		fmt.Sprintf("主机 %s:%d 拒绝连接", host, port),
		fmt.Sprintf("Connection refused by %s:%d", host, port),
		"请确认远端 sshd 服务正在运行且监听端口配置正确",
		"Confirm the remote sshd service is running and listening on the configured port",
	)
}

func NewHostUnreachableError(host, detail string) *TypedError {
	return NewTypedError(
		ErrHostUnreachable,
		fmt.Sprintf("无法连接到主机 %s（网络不可达）", host),
		fmt.Sprintf("Host %s is unreachable", host),
		"请检查主机是否在线、DNS 解析及路由网络是否畅通",
		"Verify the host is online and DNS/network routing is reachable",
	).WithDetail(detail)
}

func NewLocalOfflineError() *TypedError {
	return NewTypedError(
		ErrLocalOffline,
		"本机离线/网络切换中，已暂停远端探测",
		"Local network offline or switching; remote probing is paused",
		"等待本机网络或 VPN 恢复后将自动继续监控",
		"Monitoring will resume automatically once local network or VPN recovers",
	)
}

func NewPermissionDeniedError(scope, detail string) *TypedError {
	return NewTypedError(
		ErrPermissionDenied,
		fmt.Sprintf("当前账号无权访问 %s", scope),
		fmt.Sprintf("Permission denied accessing %s", scope),
		"请检查远端账号所属用户组（如 docker 组）或目标文件读取权限",
		"Check remote user group membership (e.g., docker group) or file read permissions",
	).WithDetail(detail)
}

func NewCommandTimeoutError(timeoutSec int) *TypedError {
	return NewTypedError(
		ErrCommandTimeout,
		fmt.Sprintf("远端命令执行超时（上限 %d 秒）", timeoutSec),
		fmt.Sprintf("Remote command timed out after %ds", timeoutSec),
		"可适当调高命令超时时间或检查远端命令是否阻塞",
		"Increase the command timeout or verify the remote command does not block",
	)
}

func NewConfirmationRequiredError(targetAlias string) *TypedError {
	return NewTypedError(
		ErrConfirmationRequired,
		fmt.Sprintf("执行前需二次确认目标主机「%s」", targetAlias),
		fmt.Sprintf("Explicit confirmation with target host '%s' is required before execution", targetAlias),
		"为防止误触生产节点，请确认目标主机名后再次执行",
		"Confirm the exact target host alias to prevent accidental execution on production nodes",
	)
}

func NewVaultDecryptFailedError(detail string) *TypedError {
	return NewTypedError(
		ErrVaultDecryptFailed,
		"凭据库解密失败，主密钥不匹配或文件被篡改",
		"Failed to decrypt credential vault; master key mismatch or data tampered",
		"请确认使用了正确的解锁口令或密钥文件",
		"Verify the vault passphrase or master key file",
	).WithDetail(detail)
}

func NewVaultCorruptError(detail string) *TypedError {
	return NewTypedError(
		ErrVaultCorrupt,
		"凭据库文件格式损坏",
		"Credential vault file is corrupt or malformed",
		"请从备份恢复或重新初始化凭据库",
		"Restore from backup or reinitialize the credential vault",
	).WithDetail(detail)
}

func NewVaultLockedError() *TypedError {
	return NewTypedError(
		ErrVaultLocked,
		"凭据库已锁定，请先解锁",
		"Credential vault is locked; unlock it first",
		"请提供主密钥或解锁口令后重试",
		"Provide the master key or passphrase to unlock the vault",
	)
}

func NewCredentialNotFoundError(id string) *TypedError {
	return NewTypedError(
		ErrCredentialNotFound,
		fmt.Sprintf("未找到凭据记录：%s", id),
		fmt.Sprintf("Credential not found: %s", id),
		"请重新为主机或 Webhook 配置认证凭据",
		"Re-enter credentials for this host or webhook",
	)
}

func NewConfigInvalidError(msgZH, msgEN string) *TypedError {
	return NewTypedError(
		ErrConfigInvalid,
		msgZH,
		msgEN,
		"请检查配置项取值范围和必填字段后重试",
		"Check configuration field values and required fields and try again",
	)
}

func NewConfigSecretForbiddenError(field string) *TypedError {
	return NewTypedError(
		ErrConfigSecretForbidden,
		fmt.Sprintf("配置文件禁止包含明文敏感凭据（检测到字段：%s）", field),
		fmt.Sprintf("Plaintext secrets are forbidden in config files (detected field: %s)", field),
		"所有密码、私钥和密钥必须仅保存在加密凭据库 vault.enc 中",
		"Passwords, private keys, and secrets must only be stored in the encrypted vault",
	)
}

func NewConfigImportInvalidError(detail string) *TypedError {
	return NewTypedError(
		ErrConfigImportInvalid,
		"导入的配置文件格式无效",
		"Imported configuration payload is invalid",
		"请确认文件为 Moni 导出的有效 JSON 配置",
		"Ensure the file is a valid JSON configuration exported by Moni",
	).WithDetail(detail)
}

func NewLicenseInvalidError(detail string) *TypedError {
	return NewTypedError(
		ErrLicenseInvalid,
		"许可证密钥无效或校验失败",
		"License key is invalid or failed checksum verification",
		"请检查密钥格式（MONI-PRO-XXXX-XXXX-CCCC）是否输入完整准确",
		"Check that the license key matches MONI-PRO-XXXX-XXXX-CCCC with no typos",
	).WithDetail(detail)
}

// ProRequiredErrorCode is the wire error constant for 403 Pro-gated responses.
const ProRequiredErrorCode = "PRO_REQUIRED"

// ProRequiredError matches PROJECT.md §3 403 contract verbatim:
// {"error": "PRO_REQUIRED", "feature": "<feature_key>", "message_zh": "...", "message_en": "..."}
type ProRequiredError struct {
	ErrorCode string `json:"error"`
	Feature   string `json:"feature"`
	MessageZH string `json:"message_zh"`
	MessageEN string `json:"message_en"`
}

func NewProRequiredError(feature, msgZH, msgEN string) *ProRequiredError {
	return &ProRequiredError{
		ErrorCode: ProRequiredErrorCode,
		Feature:   feature,
		MessageZH: msgZH,
		MessageEN: msgEN,
	}
}

func (e *ProRequiredError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s (%s): %s", e.ErrorCode, e.Feature, e.MessageEN)
}
