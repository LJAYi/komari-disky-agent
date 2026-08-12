package flags_pkg

type Config struct {
	AutoDiscoveryKey         string            `json:"auto_discovery_key" env:"AGENT_AUTO_DISCOVERY_KEY"`           // 自动发现密钥
	DisableAutoUpdate        bool              `json:"disable_auto_update" env:"AGENT_DISABLE_AUTO_UPDATE"`         // 禁用自动更新
	DisableWebSsh            bool              `json:"disable_web_ssh" env:"AGENT_DISABLE_WEB_SSH"`                 // 禁用远程控制（web ssh 和 rce）
	MemoryModeAvailable      bool              `json:"memory_mode_available" env:"AGENT_MEMORY_MODE_AVAILABLE"`     // [deprecated] 已弃用，请使用 MemoryIncludeCache
	Token                    string            `json:"token" env:"AGENT_TOKEN"`                                     // Token
	Endpoint                 string            `json:"endpoint" env:"AGENT_ENDPOINT"`                               // 面板地址
	Interval                 float64           `json:"interval" env:"AGENT_INTERVAL"`                               // 数据采集间隔，单位秒
	IgnoreUnsafeCert         bool              `json:"ignore_unsafe_cert" env:"AGENT_IGNORE_UNSAFE_CERT"`           // 忽略不安全的证书
	MaxRetries               int               `json:"max_retries" env:"AGENT_MAX_RETRIES"`                         // 最大重试次数
	ReconnectInterval        int               `json:"reconnect_interval" env:"AGENT_RECONNECT_INTERVAL"`           // 重连间隔，单位秒
	InfoReportInterval       int               `json:"info_report_interval" env:"AGENT_INFO_REPORT_INTERVAL"`       // 基础信息上报间隔，单位分钟
	IncludeNics              string            `json:"include_nics" env:"AGENT_INCLUDE_NICS"`                       // 仅统计网卡，逗号分隔的网卡名称列表，支持通配符
	ExcludeNics              string            `json:"exclude_nics" env:"AGENT_EXCLUDE_NICS"`                       // 统计时排除的网卡，逗号分隔的网卡名称列表，支持通配符
	IncludeMountpoints       string            `json:"include_mountpoints" env:"AGENT_INCLUDE_MOUNTPOINTS"`         // 磁盘统计的包含挂载点列表，使用分号分隔
	MonthRotate              int               `json:"month_rotate" env:"AGENT_MONTH_ROTATE"`                       // 流量统计的月份重置日期（0表示禁用）
	MemoryIncludeCache       bool              `json:"memory_include_cache" env:"AGENT_MEMORY_INCLUDE_CACHE"`       // 包括缓存/缓冲区的内存使用情况
	MemoryReportRawUsed      bool              `json:"memory_report_raw_used" env:"AGENT_MEMORY_REPORT_RAW_USED"`   // 使用原始内存使用情况报告
	CustomDNS                string            `json:"custom_dns" env:"AGENT_CUSTOM_DNS"`                           // 使用的自定义DNS服务器
	EnableGPU                bool              `json:"enable_gpu" env:"AGENT_ENABLE_GPU"`                           // 启用详细GPU监控
	ShowWarning              bool              `json:"show_warning" env:"AGENT_SHOW_WARNING"`                       // Windows 上显示安全警告，作为子进程运行一次
	CustomIpv4               string            `json:"custom_ipv4" env:"AGENT_CUSTOM_IPV4"`                         // 自定义 IPv4 地址
	CustomIpv6               string            `json:"custom_ipv6" env:"AGENT_CUSTOM_IPV6"`                         // 自定义 IPv6 地址
	GetIpAddrFromNic         bool              `json:"get_ip_addr_from_nic" env:"AGENT_GET_IP_ADDR_FROM_NIC"`       // 从网卡获取IP地址
	HostProc                 string            `json:"host_proc" env:"HOST_PROC"`                                   // 容器环境下宿主机/proc目录的挂载点，用于监控宿主机进程
	ConfigFile               string            `json:"config_file" env:"AGENT_CONFIG_FILE"`                         // JSON配置文件路径
	ProtocolVersion          int               `json:"protocol_version" env:"AGENT_PROTOCOL_VERSION"`               // 上报协议版本，默认2
	DisableCompression       bool              `json:"disable_compression" env:"AGENT_DISABLE_COMPRESSION"`         // 禁用v2传输压缩
	PreferIPVersion          string            `json:"prefer_ip_version" env:"AGENT_PREFER_IP_VERSION"`             // 面板连接优先使用的 IP 版本：4 或 6
	DisableExtensions        bool              `json:"disable_extensions" env:"DISKY_DISABLE_EXTENSIONS"`           // 禁用扩展 Provider 和插件快照上报
	SnapshotURL              string            `json:"snapshot_url" env:"DISKY_SNAPSHOT_URL"`                       // Komari Disky Plugin 快照接口
	SnapshotInterval         int               `json:"snapshot_interval" env:"DISKY_SNAPSHOT_INTERVAL"`             // 扩展资源快照间隔，单位秒
	SnapshotTimeout          int               `json:"snapshot_timeout" env:"DISKY_SNAPSHOT_TIMEOUT"`               // 单次快照请求超时，单位秒
	SnapshotMaxRetries       int               `json:"snapshot_max_retries" env:"DISKY_SNAPSHOT_MAX_RETRIES"`       // 快照上报失败后的重试次数
	HardwareEnabled          bool              `json:"hardware_enabled" env:"DISKY_HARDWARE_ENABLED"`               // 启用本机 Linux hwmon 只读采集
	HardwareInstance         string            `json:"hardware_instance" env:"DISKY_HARDWARE_INSTANCE"`             // Provider scope 内稳定实例名
	HardwareTTLSeconds       int               `json:"hardware_ttl_seconds" env:"DISKY_HARDWARE_TTL_SECONDS"`       // Hardware 快照 TTL
	HardwareRoot             string            `json:"hardware_root" env:"DISKY_HARDWARE_ROOT"`                     // hwmon 根目录
	DockerEnabled            bool              `json:"docker_enabled" env:"DISKY_DOCKER_ENABLED"`                   // 启用本机 Docker 资源发现
	DockerEndpoint           string            `json:"docker_endpoint" env:"DISKY_DOCKER_ENDPOINT"`                 // Docker Engine API 端点
	DockerInstance           string            `json:"docker_instance" env:"DISKY_DOCKER_INSTANCE"`                 // Provider scope 内稳定实例名
	DockerIncludeStopped     bool              `json:"docker_include_stopped" env:"DISKY_DOCKER_INCLUDE_STOPPED"`   // 包括已停止容器
	DockerRequireLabel       bool              `json:"docker_require_label" env:"DISKY_DOCKER_REQUIRE_LABEL"`       // 仅包括显式启用监控标签的容器
	DockerTTLSeconds         int               `json:"docker_ttl_seconds" env:"DISKY_DOCKER_TTL_SECONDS"`           // Docker 快照 TTL
	DockerTimeout            int               `json:"docker_timeout" env:"DISKY_DOCKER_TIMEOUT"`                   // Docker API 请求超时，单位秒
	DockerTLSCAFile          string            `json:"docker_tls_ca_file" env:"DISKY_DOCKER_TLS_CA_FILE"`           // Docker API CA 文件
	DockerTLSCertFile        string            `json:"docker_tls_cert_file" env:"DISKY_DOCKER_TLS_CERT_FILE"`       // Docker API 客户端证书
	DockerTLSKeyFile         string            `json:"docker_tls_key_file" env:"DISKY_DOCKER_TLS_KEY_FILE"`         // Docker API 客户端私钥
	DockerTLSInsecure        bool              `json:"docker_tls_insecure" env:"DISKY_DOCKER_TLS_INSECURE"`         // 跳过 Docker API TLS 验证
	DockerAllowHTTP          bool              `json:"docker_allow_http" env:"DISKY_DOCKER_ALLOW_HTTP"`             // 显式允许未加密的远程 Docker API
	ProxmoxEnabled           bool              `json:"proxmox_enabled" env:"DISKY_PROXMOX_ENABLED"`                 // 启用 Proxmox 资源发现
	ProxmoxEndpoint          string            `json:"proxmox_endpoint" env:"DISKY_PROXMOX_ENDPOINT"`               // Proxmox API 地址
	ProxmoxInstance          string            `json:"proxmox_instance" env:"DISKY_PROXMOX_INSTANCE"`               // Provider scope 内稳定实例名
	ProxmoxTokenID           string            `json:"proxmox_token_id" env:"DISKY_PROXMOX_TOKEN_ID"`               // Proxmox API Token ID
	ProxmoxTokenSecret       string            `json:"proxmox_token_secret" env:"DISKY_PROXMOX_TOKEN_SECRET"`       // Proxmox API Token Secret
	ProxmoxIncludeStopped    bool              `json:"proxmox_include_stopped" env:"DISKY_PROXMOX_INCLUDE_STOPPED"` // 包括已停止的 VM/LXC
	ProxmoxTTLSeconds        int               `json:"proxmox_ttl_seconds" env:"DISKY_PROXMOX_TTL_SECONDS"`         // Proxmox 快照 TTL
	ProxmoxTimeout           int               `json:"proxmox_timeout" env:"DISKY_PROXMOX_TIMEOUT"`                 // Proxmox API 超时，单位秒
	ProxmoxTLSInsecure       bool              `json:"proxmox_tls_insecure" env:"DISKY_PROXMOX_TLS_INSECURE"`       // 跳过本地 PVE 证书验证
	ProxmoxQGAMemory         bool              `json:"proxmox_qga_memory" env:"DISKY_PROXMOX_QGA_MEMORY"`           // 通过 QGA 读取访客系统真实内存
	WSLEnabled               bool              `json:"wsl_enabled" env:"DISKY_WSL_ENABLED"`                         // 启用 Windows WSL 发行版发现
	WSLInstance              string            `json:"wsl_instance" env:"DISKY_WSL_INSTANCE"`                       // Provider scope 内稳定实例名
	WSLTTLSeconds            int               `json:"wsl_ttl_seconds" env:"DISKY_WSL_TTL_SECONDS"`                 // WSL 快照 TTL
	WSLCollectMetrics        bool              `json:"wsl_collect_metrics" env:"DISKY_WSL_COLLECT_METRICS"`         // 采集已运行 WSL 的内部指标
	WSLNames                 map[string]string `json:"wsl_names" env:"DISKY_WSL_NAMES"`
	WSLSSHEnabled            bool              `json:"wsl_ssh_enabled" env:"DISKY_WSL_SSH_ENABLED"`
	WSLSSHInstance           string            `json:"wsl_ssh_instance" env:"DISKY_WSL_SSH_INSTANCE"`
	WSLSSHAddress            string            `json:"wsl_ssh_address" env:"DISKY_WSL_SSH_ADDRESS"`
	WSLSSHUser               string            `json:"wsl_ssh_user" env:"DISKY_WSL_SSH_USER"`
	WSLSSHPrivateKeyPath     string            `json:"wsl_ssh_private_key_path" env:"DISKY_WSL_SSH_PRIVATE_KEY_PATH"`
	WSLSSHKeyPassphrase      string            `json:"wsl_ssh_key_passphrase" env:"DISKY_WSL_SSH_KEY_PASSPHRASE"`
	WSLSSHPassword           string            `json:"wsl_ssh_password" env:"DISKY_WSL_SSH_PASSWORD"`
	WSLSSHHostKey            string            `json:"wsl_ssh_host_key" env:"DISKY_WSL_SSH_HOST_KEY"`
	WSLSSHInsecureHostKey    bool              `json:"wsl_ssh_insecure_host_key" env:"DISKY_WSL_SSH_INSECURE_HOST_KEY"`
	WSLSSHTimeout            int               `json:"wsl_ssh_timeout" env:"DISKY_WSL_SSH_TIMEOUT"`
	WSLSSHTTLSeconds         int               `json:"wsl_ssh_ttl_seconds" env:"DISKY_WSL_SSH_TTL_SECONDS"`
	WSLSSHCollectMetrics     bool              `json:"wsl_ssh_collect_metrics" env:"DISKY_WSL_SSH_COLLECT_METRICS"`
	WSLSSHNames              map[string]string `json:"wsl_ssh_names" env:"DISKY_WSL_SSH_NAMES"`
	WSLSSHParentProvider     string            `json:"wsl_ssh_parent_provider" env:"DISKY_WSL_SSH_PARENT_PROVIDER"`
	WSLSSHParentInstance     string            `json:"wsl_ssh_parent_instance" env:"DISKY_WSL_SSH_PARENT_INSTANCE"`
	WSLSSHParentResource     string            `json:"wsl_ssh_parent_resource_id" env:"DISKY_WSL_SSH_PARENT_RESOURCE_ID"`
	SlurmEnabled             bool              `json:"slurm_enabled" env:"DISKY_SLURM_ENABLED"`         // 启用本机 Slurm 资源发现
	SlurmInstance            string            `json:"slurm_instance" env:"DISKY_SLURM_INSTANCE"`       // Provider scope 内稳定实例名
	SlurmTTLSeconds          int               `json:"slurm_ttl_seconds" env:"DISKY_SLURM_TTL_SECONDS"` // Slurm 快照 TTL
	SlurmSSHEnabled          bool              `json:"slurm_ssh_enabled" env:"DISKY_SLURM_SSH_ENABLED"`
	SlurmSSHInstance         string            `json:"slurm_ssh_instance" env:"DISKY_SLURM_SSH_INSTANCE"`
	SlurmSSHAddress          string            `json:"slurm_ssh_address" env:"DISKY_SLURM_SSH_ADDRESS"`
	SlurmSSHUser             string            `json:"slurm_ssh_user" env:"DISKY_SLURM_SSH_USER"`
	SlurmSSHPrivateKeyPath   string            `json:"slurm_ssh_private_key_path" env:"DISKY_SLURM_SSH_PRIVATE_KEY_PATH"`
	SlurmSSHKeyPassphrase    string            `json:"slurm_ssh_key_passphrase" env:"DISKY_SLURM_SSH_KEY_PASSPHRASE"`
	SlurmSSHPassword         string            `json:"slurm_ssh_password" env:"DISKY_SLURM_SSH_PASSWORD"`
	SlurmSSHHostKey          string            `json:"slurm_ssh_host_key" env:"DISKY_SLURM_SSH_HOST_KEY"`
	SlurmSSHInsecureHostKey  bool              `json:"slurm_ssh_insecure_host_key" env:"DISKY_SLURM_SSH_INSECURE_HOST_KEY"`
	SlurmSSHTimeout          int               `json:"slurm_ssh_timeout" env:"DISKY_SLURM_SSH_TIMEOUT"`
	SlurmSSHTTLSeconds       int               `json:"slurm_ssh_ttl_seconds" env:"DISKY_SLURM_SSH_TTL_SECONDS"`
	SlurmSSHParentProvider   string            `json:"slurm_ssh_parent_provider" env:"DISKY_SLURM_SSH_PARENT_PROVIDER"`
	SlurmSSHParentInstance   string            `json:"slurm_ssh_parent_instance" env:"DISKY_SLURM_SSH_PARENT_INSTANCE"`
	SlurmSSHParentResource   string            `json:"slurm_ssh_parent_resource_id" env:"DISKY_SLURM_SSH_PARENT_RESOURCE_ID"`
	NVIDIAEnabled            bool              `json:"nvidia_enabled" env:"DISKY_NVIDIA_ENABLED"`
	NVIDIAInstance           string            `json:"nvidia_instance" env:"DISKY_NVIDIA_INSTANCE"`
	NVIDIATTLSeconds         int               `json:"nvidia_ttl_seconds" env:"DISKY_NVIDIA_TTL_SECONDS"`
	NVIDIASSHEnabled         bool              `json:"nvidia_ssh_enabled" env:"DISKY_NVIDIA_SSH_ENABLED"`
	NVIDIASSHInstance        string            `json:"nvidia_ssh_instance" env:"DISKY_NVIDIA_SSH_INSTANCE"`
	NVIDIASSHAddress         string            `json:"nvidia_ssh_address" env:"DISKY_NVIDIA_SSH_ADDRESS"`
	NVIDIASSHUser            string            `json:"nvidia_ssh_user" env:"DISKY_NVIDIA_SSH_USER"`
	NVIDIASSHPrivateKeyPath  string            `json:"nvidia_ssh_private_key_path" env:"DISKY_NVIDIA_SSH_PRIVATE_KEY_PATH"`
	NVIDIASSHKeyPassphrase   string            `json:"nvidia_ssh_key_passphrase" env:"DISKY_NVIDIA_SSH_KEY_PASSPHRASE"`
	NVIDIASSHPassword        string            `json:"nvidia_ssh_password" env:"DISKY_NVIDIA_SSH_PASSWORD"`
	NVIDIASSHHostKey         string            `json:"nvidia_ssh_host_key" env:"DISKY_NVIDIA_SSH_HOST_KEY"`
	NVIDIASSHInsecureHostKey bool              `json:"nvidia_ssh_insecure_host_key" env:"DISKY_NVIDIA_SSH_INSECURE_HOST_KEY"`
	NVIDIASSHTimeout         int               `json:"nvidia_ssh_timeout" env:"DISKY_NVIDIA_SSH_TIMEOUT"`
	NVIDIASSHTTLSeconds      int               `json:"nvidia_ssh_ttl_seconds" env:"DISKY_NVIDIA_SSH_TTL_SECONDS"`
	NVIDIASSHParentProvider  string            `json:"nvidia_ssh_parent_provider" env:"DISKY_NVIDIA_SSH_PARENT_PROVIDER"`
	NVIDIASSHParentInstance  string            `json:"nvidia_ssh_parent_instance" env:"DISKY_NVIDIA_SSH_PARENT_INSTANCE"`
	NVIDIASSHParentResource  string            `json:"nvidia_ssh_parent_resource_id" env:"DISKY_NVIDIA_SSH_PARENT_RESOURCE_ID"`
}

var GlobalConfig = &Config{}
