# Configuration Guide

The Collibra MCP Server supports configuration through multiple methods, with the following precedence order (highest to lowest):

1. **Command-line Flags**
2. **Environment Variables**
3. **Configuration File**
4. **Default Values**

## Environment Variables

The server can be configured using the following environment variables:

### Required Variables
- `COLLIBRA_MCP_API_URL` - Collibra API base URL (e.g., `https://your-instance.collibra.com`)

### Authentication Variables (Optional)
- `COLLIBRA_MCP_API_USR` - Collibra username (optional if using client-provided auth)
- `COLLIBRA_MCP_API_PWD` - Collibra password (optional if using client-provided auth)

### Optional Variables
- `COLLIBRA_MCP_MODE` - Server mode: `stdio` (default), `http`, `http-sse`, or `http-streamable`
- `COLLIBRA_MCP_HTTP_PORT` - HTTP server port (default: 8080, only used in HTTP modes)
- `COLLIBRA_MCP_HTTP_GENERATE_AUTH_TOKEN` - Generate a bearer token at startup, log it once, and require it on every HTTP request (default: false, only used in HTTP modes with server-wide credentials)
- `COLLIBRA_MCP_HTTP_AUTH_TOKEN` - Use this bearer token (32+ characters, e.g. `openssl rand -hex 16`) instead of a generated one; set only one of the two
- `COLLIBRA_MCP_API_SKIP_TLS_VERIFY` - Skip TLS certificate verification (default: false)
- `COLLIBRA_MCP_API_PROXY` | `HTTP_PROXY` | `HTTPS_PROXY`  - HTTP proxy URL for API requests (e.g., `http://proxy.example.com:8080`)
- `COLLIBRA_MCP_ENABLED_TOOLS` - Comma-separated list of tool names to enable instead of enabling all tools (cannot be used with `COLLIBRA_MCP_DISABLED_TOOLS`)
- `COLLIBRA_MCP_DISABLED_TOOLS` - Comma-separated list of tool names to disable while enabling the remaining tools (cannot be used with `COLLIBRA_MCP_ENABLED_TOOLS`)
- `COLLIBRA_MCP_ENABLE_DEBUG_TOOLS` - Register debug tools (e.g. `get_debug_mcp_init_request`) that are hidden by default. Set to `true` to enable. Off by default.
- `COLLIBRA_MCP_DATA_QUALITY` - Register the data quality tools (data quality jobs, rules and rule templates), which are not registered by default. Set to `true` to enable. Off by default. Not an experimental feature: see [the README](../README.md#data-quality-tools)
- `COLLIBRA_MCP_EXPERIMENTAL` - Comma-separated list of opt-in experimental features to enable. Off by default; unknown names log a warning but do not fail startup. Currently known: `context-specifications` and `skills` (see [SKILLS.md](../SKILLS.md))
- `COLLIBRA_MCP_SKILLS_DIR` - Optional path to an external skills directory. When set, its skills are merged on top of the embedded catalog and same-named skills (e.g. `collibra/lineage`) fully replace the embedded entry. Requires the `skills` experimental feature. `~` and `~user` are expanded. A skill may declare `requires: <capability>` in its frontmatter to be served only when that capability is on (`data-quality` is the only one today); an unrecognized value fails catalog load and the server does not start, so a capability rename is a breaking change for such a skill.

## Configuration File

You can also use a YAML configuration file. The server looks for `mcp.yaml` in the following locations:

1. Current directory (`.`)
2. `$HOME/.config/collibra/`
3. `/etc/collibra/`

### Example mcp.yaml

```yaml
api:
  url: "https://your-collibra-instance.com"
  username: "your-username"      # optional - can be provided by client
  password: "your-password"      # optional - can be provided by client
  http-skip-tls-verify: false
  proxy: "http://proxy.example.com:8080"  # optional

mcp:
  mode: "stdio"  # or "http", "http-sse", "http-streamable"
  http:
    port: 8080

  # optionally enable OR disable specific tools using the tool names listed in the README.md file. 
  # enabled-tools: []  
  # disabled-tools: []

  # optionally register debug tools that are hidden by default (e.g. get_debug_mcp_init_request).
  # enable-debug-tools: false

  # optionally register the data quality tools, which are off by default
  # data-quality: false

  # optionally opt in to experimental features (off by default)
  # experimental:
  #   - "skills"

  # optional external skills directory (requires the 'skills' experimental feature)
  # skills-dir: "~/.collibra/skills"
```

## Configuration Structure

The configuration is organized into two main sections:

### API Configuration (`api`)
- `url` - Collibra API base URL (required)
- `username` - Authentication username (optional - can be provided by client requests)
- `password` - Authentication password (optional - can be provided by client requests)
- `http-skip-tls-verify` - Whether to skip TLS certificate verification (boolean)
- `proxy` - HTTP proxy URL for API requests (optional)

### MCP Configuration (`mcp`)
- `mode` - Transport mode (`stdio`, `http`, `http-sse`, or `http-streamable`)
- `http` section:
  - `port` - HTTP server port number
  - `generate-auth-token` - optional boolean. Generates a bearer token at startup, logs it once, and requires `Authorization: Bearer <token>` on every HTTP request. Requires server-wide credentials. Defaults to `false`.
  - `auth-token` - optional bearer token (32+ characters, e.g. `openssl rand -hex 16`) required on every HTTP request, instead of a generated one. Requires server-wide credentials. Set only one of `generate-auth-token` and `auth-token`.
- `stdio` section: (currently empty, reserved for future stdio-specific settings)
- `enabled-tools` - optional list of tool names to be enabled instead of enabling all tools.  Cannot be used with `disabled-tools`
- `disabled-tools` - optional list of tool names to be disabled while enabling remaining tools.  Cannot be used with `enabled-tools`
- `enable-debug-tools` - optional boolean. When `true`, registers debug tools that are hidden by default (e.g. `get_debug_mcp_init_request`). Defaults to `false`.
- `data-quality` - optional boolean. When `true`, registers the data quality tools (data quality jobs, rules and rule templates), which are otherwise not registered at all. Defaults to `false`. A capability flag, not an experimental feature; `enabled-tools` cannot re-open the gate, and the data quality skills are only served when it is on. See [the README](../README.md#data-quality-tools).
- `experimental` - optional list of opt-in experimental features to enable. Off by default; unknown names log a warning but do not fail startup. Currently known: `context-specifications` and `skills` (see [SKILLS.md](../SKILLS.md))
- `skills-dir` - optional path to an external skills directory whose contents merge on top of the embedded catalog. Same-named skills fully replace the embedded entry. Requires the `skills` experimental feature. `~` and `~user` are expanded. A skill's `requires: <capability>` frontmatter gates it on a capability flag; an unrecognized value fails catalog load and the server does not start.

## Authentication Approaches

The server supports two authentication methods:

### Server-wide Authentication
Configure credentials at the server level. All API requests will use these credentials:
- Use this when running over the stdio transport
- Set `COLLIBRA_MCP_API_USR` and `COLLIBRA_MCP_API_PWD` environment variables
- Or configure `username` and `password` in the config file
- **Warning**: This approach attributes all actions to a single service account
- **Warning**: Over HTTP, any local process that can reach the port acts as that account and any `Authorization` header sent by clients is ignored. Set `generate-auth-token` or `auth-token` to require a bearer token from callers

### Client-provided Authentication (Recommended)
Let MCP clients provide Basic Auth headers with each request:
- Use this when running over the http transport
- Omit `username` and `password` from server configuration
- MCP clients include `Authorization: Basic <credentials>` headers in requests
- **Benefit**: Proper attribution of actions to individual users
- **Note**: Only works with HTTP transport modes, not stdio mode.

### User ID Header
Every request the server sends to Collibra carries an `x-mcp-user-id` header holding the UUID of the
user its credentials belong to, whenever that user can be resolved, so Collibra can attribute MCP
traffic to a user:
- The UUID is the `id` returned by `GET /rest/2.0/users/current`, called with the same `Authorization`
  value as the request. The lookup itself does not carry `x-mcp-user-id`.
- Successful lookups are cached per credential for 10 minutes, in a cache of at most 1000 credentials
  that evicts the least recently used one. Concurrent requests on the same credential share a single lookup.
- A lookup that has not answered within 500 milliseconds is abandoned. If the lookup fails, the
  request is sent without the header and the failure is cached, so a struggling Collibra is not sent
  a lookup with every request:
  - A failure that a retry would repeat is cached for 10 minutes, like a successful lookup: any 4xx
    response other than 408 and 429, and a 200 response without an `id`.
  - A transient failure is cached for 30 seconds: the 500 millisecond timeout, a network or transport
    error, a 5xx, 408 or 429 response, a 200 response whose body cannot be decoded or exceeds 1 MiB,
    and an unexpected error inside the lookup.
  - A 401 or 403 is logged at debug level; every other failure is logged as a warning.
- With server-wide credentials (`username`/`password`) the lookup uses those credentials, so every
  request carries the service account's UUID.
- A request with no `Authorization` header makes no lookup and carries no `x-mcp-user-id`.
- An `x-mcp-user-id` header sent by the MCP client is never forwarded to Collibra.

## Usage Examples

### Using Environment Variables

```bash
# Stdio mode (default)
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_API_USR="your-username"
export COLLIBRA_MCP_API_PWD="your-password"
./mcp-server

# HTTP mode with custom port (server-wide auth)
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_API_USR="your-username"
export COLLIBRA_MCP_API_PWD="your-password"
export COLLIBRA_MCP_MODE="http"
export COLLIBRA_MCP_HTTP_PORT="9000"
./mcp-server

# HTTP mode with client-provided auth (recommended)
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_MODE="http"
export COLLIBRA_MCP_HTTP_PORT="9000"
./mcp-server

# Skip TLS verification (for development/testing)
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_API_USR="your-username"
export COLLIBRA_MCP_API_PWD="your-password"
export COLLIBRA_MCP_API_SKIP_TLS_VERIFY="true"
./mcp-server

# Using a proxy
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_API_USR="your-username"
export COLLIBRA_MCP_API_PWD="your-password"
export COLLIBRA_MCP_API_PROXY="http://proxy.example.com:8080" # Or use HTTP_PROXY or HTTPS_PROXY
./mcp-server

# Enabling specific tools only
export COLLIBRA_MCP_API_URL="https://your-instance.collibra.com"
export COLLIBRA_MCP_API_USR="your-username"
export COLLIBRA_MCP_API_PWD="your-password"
export COLLIBRA_MCP_ENABLED_TOOLS="search_asset_keyword,get_asset_details,list_asset_types"
./mcp-server
```

### Using Configuration File

1. Copy `config/mcp.yaml.example` to `mcp.yaml`
2. Update the values in `mcp.yaml`
3. Run: `./mcp-server`

### Mixed Configuration

You can mix configuration file and environment variables. Environment variables will override config file values:

```bash
# Use mcp.yaml for most settings, override port via env var
export COLLIBRA_MCP_HTTP_PORT="9000"
./mcp-server
```

## Server Modes

### Stdio Mode (`mode: "stdio"`)
- **Default mode**
- Uses standard input/output for communication
- Suitable for MCP client integration
- HTTP port setting is ignored

### HTTP Mode (`mode: "http"`)
- Provides HTTP transport using Server-Sent Events (SSE)
- Listens on `localhost` only for security
- Configurable port (default: 8080)
- Suitable for web-based integrations
- Default HTTP implementation when no specific sub-mode is specified

#### HTTP Sub-modes
The HTTP mode supports different transport implementations:

- `"http"` - Default HTTP mode using SSE (Server-Sent Events)
- `"http-sse"` - Explicitly uses SSE transport (same as default "http")
- `"http-streamable"` - Uses streamable HTTP transport for different client requirements

**Note:** HTTP sub-modes are internal implementation details. For most use cases, simply use `mode: "http"`.

## Security Notes

- The server binds to `localhost` only in HTTP mode for security
- Store sensitive configuration (passwords) in environment variables rather than config files when possible
- Ensure config files have appropriate permissions if they contain credentials
- Use `http-skip-tls-verify: true` only for development/testing environments with self-signed certificates

## File Locations

The configuration system follows the XDG Base Directory specification:

- **Current directory**: `./mcp.yaml`
- **User config**: `$HOME/.config/collibra/mcp.yaml`
- **System config**: `/etc/collibra/mcp.yaml`

## Environment Variable Prefix

All environment variables use the `COLLIBRA_MCP_` prefix. The configuration system automatically maps:

- `COLLIBRA_MCP_API_URL` → `api.url`
- `COLLIBRA_MCP_API_USR` → `api.username`
- `COLLIBRA_MCP_API_PWD` → `api.password`
- `COLLIBRA_MCP_API_SKIP_TLS_VERIFY` → `api.http-skip-tls-verify`
- `COLLIBRA_MCP_API_PROXY` → `api.proxy`
- `HTTP_PROXY` → `api.proxy`
- `HTTPS_PROXY` → `api.proxy` 
- `COLLIBRA_MCP_MODE` → `mcp.mode`
- `COLLIBRA_MCP_HTTP_PORT` → `mcp.http.port`
- `COLLIBRA_MCP_HTTP_GENERATE_AUTH_TOKEN` → `mcp.http.generate-auth-token`
- `COLLIBRA_MCP_HTTP_AUTH_TOKEN` → `mcp.http.auth-token`
- `COLLIBRA_MCP_ENABLED_TOOLS` → `mcp.enabled-tools`
- `COLLIBRA_MCP_DISABLED_TOOLS` → `mcp.disabled-tools`
- `COLLIBRA_MCP_ENABLE_DEBUG_TOOLS` → `mcp.enable-debug-tools`
- `COLLIBRA_MCP_DATA_QUALITY` → `mcp.data-quality`
- `COLLIBRA_MCP_EXPERIMENTAL` → `mcp.experimental`
- `COLLIBRA_MCP_SKILLS_DIR` → `mcp.skills-dir`
