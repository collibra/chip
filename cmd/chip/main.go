package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/collibra/chip/pkg/chip"
	"github.com/collibra/chip/pkg/skills"
	"github.com/collibra/chip/pkg/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	config := Init()

	slog.Info(fmt.Sprintf("Starting Collibra MCP server (version: %s)...", chip.Version))

	if config.Api.Url == "" {
		slog.Error("Missing Api url")
		os.Exit(1)
	}

	if config.Api.Username != "" && config.Api.Password != "" {
		slog.Warn("Using a single basic auth header for all requests is not recommended as it will result in all actions being attributed to the same account. Consider setting an appropriate basic auth header for each request.")
	}

	if warnsServerWideCredentialsOverHttp(config) {
		slog.Warn("HTTP mode with server-wide credentials: any local process that can reach the port acts as the configured account, and nothing authenticates the caller. Set generate-http-auth-token or http-auth-token to require a bearer token.")
	}

	client := newCollibraClient(config)

	toolConfig := &chip.ServerToolConfig{
		EnabledTools:     config.Mcp.EnabledTools,
		DisabledTools:    config.Mcp.DisabledTools,
		EnableDebugTools: config.Mcp.EnableDebugTools,
		DataQuality:      config.Mcp.DataQuality,
		Experimental:     config.Mcp.Experimental,
		SkillsDir:        config.Mcp.SkillsDir,
	}

	serverOpts := []chip.ServerOption{
		chip.WithToolMiddleware(chip.ToolMiddlewareFunc(setCollibraHost(config.Api.Url))),
	}
	if skills.Enabled(toolConfig) {
		slog.Info("Experimental feature enabled: skills")
		serverOpts = append(serverOpts, chip.WithReplacementInstructions(skills.Instructions))
	}
	if toolConfig.IsExperimentalEnabled(tools.ContextSpecificationsFeature) {
		slog.Info("Experimental feature enabled: context-specifications")
	}
	if toolConfig.DataQuality {
		slog.Info("Data quality tools enabled")
	}
	server := chip.NewServer(serverOpts...)

	if err := tools.RegisterAll(server, client, toolConfig); err != nil {
		slog.Error(fmt.Sprintf("Failed to register tools: %v", err))
		os.Exit(1)
	}

	if config.Mcp.Mode == "stdio" {
		runStdioServer(server)
	} else if isHttpMode(config.Mcp.Mode) {
		runHttpServer(config.Mcp.Mode, server, config.Mcp.Http)
	} else {
		slog.Error(fmt.Sprintf("Invalid server mode: '%s'", config.Mcp.Mode))
		os.Exit(1)
	}
}

func runStdioServer(server *chip.Server) {
	slog.Info("Listening on stdio")
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		slog.Error(fmt.Sprintf("Failed to run stdio server: %v", err))
		os.Exit(1)
	}
}

func runHttpServer(mode string, server *chip.Server, httpConfig HttpConfig) {
	var handler http.Handler

	switch mode {
	case "http", "http-streamable":
		slog.Info("Using streamable http handler")
		handler = mcp.NewStreamableHTTPHandler(func(req *http.Request) *mcp.Server {
			return &server.Server
		}, &mcp.StreamableHTTPOptions{
			Stateless: true,
		})
	case "http-sse":
		slog.Info("Using SSE http handler")
		handler = mcp.NewSSEHandler(func(req *http.Request) *mcp.Server {
			return &server.Server
		}, &mcp.SSEOptions{})
	default:
		slog.Error(fmt.Sprintf("Invalid HTTP mode: %s (must be 'http', 'http-sse' or 'http-streamable')", mode))
		os.Exit(1)
	}

	if authRequired(httpConfig) {
		token, generated, err := resolveBearerToken(httpConfig)
		if err != nil {
			slog.Error(fmt.Sprintf("Failed to generate bearer token: %v", err))
			os.Exit(1)
		}
		if generated {
			slog.Info(fmt.Sprintf("Bearer token for this run (send as 'Authorization: Bearer <token>'): %s", token))
		} else {
			slog.Info("Bearer token required on every HTTP request (send as 'Authorization: Bearer <token>')")
		}
		handler = requireBearer(token, handler)
	}

	httpServer := &http.Server{
		Addr:    fmt.Sprintf("localhost:%d", httpConfig.Port),
		Handler: handler,
	}

	slog.Warn("HTTP server is only listening on localhost for security reasons.")
	slog.Info(fmt.Sprintf("Listening on localhost:%d", httpConfig.Port))
	if err := httpServer.ListenAndServe(); err != nil {
		slog.Error(fmt.Sprintf("Failed to start HTTP server: %v", err))
		os.Exit(1)
	}
}

func setCollibraHost(collibraHost string) func(ctx context.Context, toolRequest *mcp.CallToolRequest, next chip.CallToolFunc) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, toolRequest *mcp.CallToolRequest, next chip.CallToolFunc) (*mcp.CallToolResult, error) {
		ctx = chip.SetCollibraHost(ctx, collibraHost)
		slog.InfoContext(ctx, fmt.Sprintf("Calling tool: %s", toolRequest.Params.Name), "tool_name", toolRequest.Params.Name)
		return next(ctx, toolRequest)
	}
}
