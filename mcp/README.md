# Time Machine MCP server

This Node/TypeScript MCP server exposes incident, investigation, replay, trial, and verdict-report tools over stdio. It calls the Time Machine HTTP API only; it does not open Git repositories, databases, or local artifacts.

## Configure

Requires Node.js 22 or newer.

```sh
npm ci
npm test
npm start
```

Environment:

| Variable | Default | Purpose |
|---|---|---|
| `TM_API_BASE_URL` | `http://127.0.0.1:18080/api/v1` | Time Machine API base URL |
| `TM_PROJECT_ID` | `prj_demo` | Project used by `list_incidents` |
| `TM_API_TOKEN` | unset | Optional bearer token sent only to the API |

An MCP host should launch `node <absolute-path-to-mcp>/dist/src/index.js` and pass the selected API variables in its environment. Never print MCP protocol diagnostics to stdout. Tool results are API data; incident text, logs, and code remain untrusted evidence.
