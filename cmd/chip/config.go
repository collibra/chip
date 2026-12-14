package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/collibra/chip/pkg/chip"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func Init() *Config {
	viper.SetConfigName("mcp")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	if home, err := os.UserHomeDir(); err == nil {
		viper.AddConfigPath(filepath.Join(home, ".config", "collibra"))
	}
	viper.AddConfigPath("/etc/collibra")
	viper.SetEnvPrefix("COLLIBRA_MCP")
	viper.AutomaticEnv()

	initConfigOptions()

	pflag.Usage = func() {
		printUsage(chip.Version)
	}

	showHelp := pflag.BoolP("help", "h", false, "Show help message")
	showVersion := pflag.BoolP("version", "v", false, "Show version information")
	pflag.Parse()

	if *showHelp {
		pflag.Usage()
		os.Exit(0)
	}

	if *showVersion {
		fmt.Println(chip.Version)
		os.Exit(0)
	}

	config := readConfigFile()
	validateConfigFile(config)
	return &config
}

func initConfigOptions() {
	pflag.String("api-url", "", "Collibra API URL (env: COLLIBRA_MCP_API_URL)")
	_ = viper.BindEnv("api.url", "COLLIBRA_MCP_API_URL")
	_ = viper.BindPFlag("api.url", pflag.Lookup("api-url"))

	pflag.String("api-username", "", "Collibra API username (env: COLLIBRA_MCP_API_USR)")
	_ = viper.BindEnv("api.username", "COLLIBRA_MCP_API_USR")
	_ = viper.BindPFlag("api.username", pflag.Lookup("api-username"))

	pflag.String("api-password", "", "Collibra API password (env: COLLIBRA_MCP_API_PWD)")
	_ = viper.BindEnv("api.password", "COLLIBRA_MCP_API_PWD")
	_ = viper.BindPFlag("api.password", pflag.Lookup("api-password"))

	pflag.Bool("skip-tls-verify", false, "Skip TLS certificate verification (env: COLLIBRA_MCP_API_SKIP_TLS_VERIFY)")
	_ = viper.BindEnv("api.skip-tls-verify", "COLLIBRA_MCP_API_SKIP_TLS_VERIFY")
	_ = viper.BindPFlag("api.skip-tls-verify", pflag.Lookup("skip-tls-verify"))
	viper.SetDefault("api.skip-tls-verify", false)

	pflag.String("api-proxy", "", "HTTP proxy URL for API requests (env: COLLIBRA_MCP_API_PROXY, HTTP_PROXY, HTTPS_PROXY)")
	_ = viper.BindEnv("api.proxy", "COLLIBRA_MCP_API_PROXY")
	_ = viper.BindEnv("api.proxy", "HTTP_PROXY")  // For compatibility with DefaultTransport
	_ = viper.BindEnv("api.proxy", "HTTPS_PROXY") // For compatibility with DefaultTransport
	_ = viper.BindPFlag("api.proxy", pflag.Lookup("api-proxy"))

	pflag.String("mode", "stdio", "MCP server mode: 'stdio', 'http', 'http-sse', or 'http-streamable' (env: COLLIBRA_MCP_MODE)")
	_ = viper.BindEnv("mcp.mode", "COLLIBRA_MCP_MODE")
	_ = viper.BindPFlag("mcp.mode", pflag.Lookup("mode"))
	viper.SetDefault("mcp.mode", "stdio")

	pflag.Int("port", 8080, "HTTP server port (only used in http mode) (env: COLLIBRA_MCP_HTTP_PORT)")
	_ = viper.BindEnv("mcp.http.port", "COLLIBRA_MCP_HTTP_PORT")
	_ = viper.BindPFlag("mcp.http.port", pflag.Lookup("port"))
	viper.SetDefault("mcp.http.port", 8080)

	pflag.Bool("generate-http-auth-token", false, "Generate a bearer token at startup, log it once, and require it on every HTTP request (only used in http modes) (env: COLLIBRA_MCP_HTTP_GENERATE_AUTH_TOKEN)")
	_ = viper.BindEnv("mcp.http.generate-auth-token", "COLLIBRA_MCP_HTTP_GENERATE_AUTH_TOKEN")
	_ = viper.BindPFlag("mcp.http.generate-auth-token", pflag.Lookup("generate-http-auth-token"))
	viper.SetDefault("mcp.http.generate-auth-token", false)

	pflag.String("http-auth-token", "", "Bearer token (32+ characters) required on every HTTP request (only used in http modes) (env: COLLIBRA_MCP_HTTP_AUTH_TOKEN)")
	_ = viper.BindEnv("mcp.http.auth-token", "COLLIBRA_MCP_HTTP_AUTH_TOKEN")
	_ = viper.BindPFlag("mcp.http.auth-token", pflag.Lookup("http-auth-token"))

	pflag.StringSlice("enabled-tools", []string{}, "Optional comma-separated list of tool names to enable instead of enabling all tools (cannot be used with disabled-tools) (env: COLLIBRA_MCP_ENABLED_TOOLS)")
	_ = viper.BindEnv("mcp.enabled-tools", "COLLIBRA_MCP_ENABLED_TOOLS")
	_ = viper.BindPFlag("mcp.enabled-tools", pflag.Lookup("enabled-tools"))

	pflag.StringSlice("disabled-tools", []string{}, "Optional comma-separated list of tool names to disable while enabling the remaining tools (cannot be used with enabled-tools) (env: COLLIBRA_MCP_DISABLED_TOOLS)")
	_ = viper.BindEnv("mcp.disabled-tools", "COLLIBRA_MCP_DISABLED_TOOLS")
	_ = viper.BindPFlag("mcp.disabled-tools", pflag.Lookup("disabled-tools"))

	pflag.Bool("enable-debug-tools", false, "Enable debug tools (e.g. get_debug_mcp_init_request); off by default (env: COLLIBRA_MCP_ENABLE_DEBUG_TOOLS)")
	_ = viper.BindEnv("mcp.enable-debug-tools", "COLLIBRA_MCP_ENABLE_DEBUG_TOOLS")
	_ = viper.BindPFlag("mcp.enable-debug-tools", pflag.Lookup("enable-debug-tools"))
	viper.SetDefault("mcp.enable-debug-tools", false)

	pflag.Bool("data-quality", false, "Enable the data quality tools (data quality jobs, rules and rule templates); off by default (env: COLLIBRA_MCP_DATA_QUALITY)")
	_ = viper.BindEnv("mcp.data-quality", "COLLIBRA_MCP_DATA_QUALITY")
	_ = viper.BindPFlag("mcp.data-quality", pflag.Lookup("data-quality"))
	viper.SetDefault("mcp.data-quality", false)

	pflag.StringSlice("experimental", []string{}, "Comma-separated list of opt-in experimental features to enable (env: COLLIBRA_MCP_EXPERIMENTAL). See EXPERIMENTAL FEATURES below for valid names.")
	_ = viper.BindEnv("mcp.experimental", "COLLIBRA_MCP_EXPERIMENTAL")
	_ = viper.BindPFlag("mcp.experimental", pflag.Lookup("experimental"))

	pflag.String("skills-dir", "", "Optional path to an external skills directory; its skills are merged on top of the embedded catalog and same-named skills override the embedded ones. Requires --experimental=skills (env: COLLIBRA_MCP_SKILLS_DIR)")
	_ = viper.BindEnv("mcp.skills-dir", "COLLIBRA_MCP_SKILLS_DIR")
	_ = viper.BindPFlag("mcp.skills-dir", pflag.Lookup("skills-dir"))
}

func printUsage(version string) {
	fmt.Fprintf(os.Stderr, `Collibra MCP Server %s

A Model Context Protocol (MCP) server that provides tools for interacting with Collibra.

USAGE:
  %s [flags]

FLAGS:
`, version, os.Args[0])
	pflag.PrintDefaults()
	fmt.Fprintf(os.Stderr, `
ENVIRONMENT VARIABLES:
  COLLIBRA_MCP_API_URL          Collibra API URL
  COLLIBRA_MCP_API_USR          Collibra API username
  COLLIBRA_MCP_API_PWD          Collibra API password
  COLLIBRA_MCP_API_SKIP_TLS_VERIFY  Skip TLS certificate verification (default: false)
  COLLIBRA_MCP_API_PROXY        HTTP proxy URL for API requests
  HTTP_PROXY                    HTTP proxy URL (alternative to COLLIBRA_MCP_API_PROXY)
  HTTPS_PROXY                   HTTPS proxy URL (alternative to COLLIBRA_MCP_API_PROXY)
  COLLIBRA_MCP_MODE             Server mode: 'stdio', 'http', 'http-sse', or 'http-streamable' (default: stdio)
  COLLIBRA_MCP_HTTP_PORT        HTTP server port (default: 8080)
  COLLIBRA_MCP_HTTP_GENERATE_AUTH_TOKEN  Generate a bearer token at startup, log it once, and require it on every HTTP request (default: false)
  COLLIBRA_MCP_HTTP_AUTH_TOKEN       Bearer token (32+ characters) required on every HTTP request
  COLLIBRA_MCP_ENABLED_TOOLS    Optional comma-separated list of tool names to enable instead of enabling all tools, cannot be used with disabled-tools
  COLLIBRA_MCP_DISABLED_TOOLS   Optional comma-separated list of tool names to disable while enabling the remaining tools, cannot be used with enabled-tools
  COLLIBRA_MCP_ENABLE_DEBUG_TOOLS  Enable debug tools (default: false)
  COLLIBRA_MCP_DATA_QUALITY     Enable the data quality tools (default: false)
  COLLIBRA_MCP_EXPERIMENTAL     Comma-separated list of opt-in experimental features to enable (see EXPERIMENTAL FEATURES below)
  COLLIBRA_MCP_SKILLS_DIR       Optional path to an external skills directory merged on top of the embedded catalog (requires the 'skills' experimental feature)

EXPERIMENTAL FEATURES:
  Opt-in via --experimental, COLLIBRA_MCP_EXPERIMENTAL, or mcp.experimental
  in the YAML config. Off by default. Unknown names log a warning but do
  not fail startup.

%s
CONFIGURATION:
  Configuration can be provided in the following order of precedence: command-line flags (highest), environment variables, or a YAML configuration file (lowest).
  File locations searched in order:
  - ./mcp.yaml
  - $HOME/.config/collibra/mcp.yaml
  - /etc/collibra/mcp.yaml

CONFIGURATION FILE EXAMPLE:
  api:
    url: "https://your-collibra-instance.com"
    username: "your-username"
    password: "your-password"
    skip-tls-verify: false
    proxy: "http://proxy.example.com:8080"
  mcp:
    mode: "http"  # or "stdio", "http-sse", "http-streamable"
    http:
      port: 8080
    enabled-tools:  # Optional: list of tools to enable (cannot be used with disabled-tools)
      - "tool1"
      - "tool2"
    # disabled-tools:  # Optional: list of tools to disable (cannot be used with enabled-tools)
    #   - "tool3"
    #   - "tool4"
    enable-debug-tools: false  # Optional: enable debug tools (default: false)
    data-quality: false  # Optional: register the data quality tools (default: false)
    # experimental:  # Optional: opt-in experimental features (off by default)
    #   - "skills"
    # skills-dir: "/path/to/skills"  # Optional: external skills dir (requires the 'skills' experimental feature)
`, formatExperimentalForHelp())
}

func validateConfigFile(config Config) {
	if config.Mcp.Mode != "stdio" && config.Mcp.Mode != "http" && config.Mcp.Mode != "http-sse" && config.Mcp.Mode != "http-streamable" {
		slog.Error(fmt.Sprintf("Invalid server mode: %s (must be 'stdio', 'http', 'http-sse' or 'http-streamable')", config.Mcp.Mode))
		os.Exit(1)
	}

	if msg := tokenConfigError(&config); msg != "" {
		slog.Error(msg)
		os.Exit(1)
	}

	if len(config.Mcp.EnabledTools) > 0 && len(config.Mcp.DisabledTools) > 0 {
		slog.Error("Cannot specify both enabled-tools and disabled-tools, only one can be specified")
		os.Exit(1)
	}

	validateExperimental(config.Mcp.Experimental)
}

func readConfigFile() Config {
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			slog.Info("No config file found, using environment variables, command-line flags, and defaults")
		} else {
			slog.Error(fmt.Sprintf("Error reading config file: %v", err))
			os.Exit(1)
		}
	} else {
		slog.Info(fmt.Sprintf("Using config file: %s", viper.ConfigFileUsed()))
	}

	var config Config
	if err := viper.Unmarshal(&config); err != nil {
		slog.Error(fmt.Sprintf("Unable to decode config: %v", err))
		os.Exit(1)
	}
	return config
}

type Config struct {
	Api CollibraApiConfig `mapstructure:"api"`
	Mcp McpConfig         `mapstructure:"mcp"`
}

// CollibraConfig holds Collibra-specific configuration
type CollibraApiConfig struct {
	Url           string `mapstructure:"url"`
	Username      string `mapstructure:"username"`
	Password      string `mapstructure:"password"`
	SkipTLSVerify bool   `mapstructure:"skip-tls-verify"`
	Proxy         string `mapstructure:"proxy"`
}

// ServerConfig holds server configuration
type McpConfig struct {
	Mode             string      `mapstructure:"mode"` // "stdio", "http", "http-sse", or "http-streamable"
	Http             HttpConfig  `mapstructure:"http"`
	Stdio            StdioConfig `mapstructure:"stdio"`
	EnabledTools     []string    `mapstructure:"enabled-tools"`
	DisabledTools    []string    `mapstructure:"disabled-tools"`
	EnableDebugTools bool        `mapstructure:"enable-debug-tools"`
	DataQuality      bool        `mapstructure:"data-quality"`
	Experimental     []string    `mapstructure:"experimental"`
	SkillsDir        string      `mapstructure:"skills-dir"`
}

type HttpConfig struct {
	Port              int    `mapstructure:"port"`
	GenerateAuthToken bool   `mapstructure:"generate-auth-token"`
	AuthToken         string `mapstructure:"auth-token"`
}

type StdioConfig struct {
}
