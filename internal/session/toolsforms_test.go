package session

// Claude Code's question about a folder's tool servers as the session's
// tests draw it: its form for one server (its foot "Enter to confirm ·
// Esc to reject") and its form for several (a count and "new" in its
// heading, boxes ticked as first drawn, "Enable selected" under them, its
// foot "Space to select · Esc to reject all"), each under a rule.
const (
	toolsOneFrame     = "────────────────────────────────────────────────────────────────────────────────\r\n  New MCP server found in this project: tools\r\n\r\n  MCP servers may execute code or access system resources.\r\n\r\n    Use this MCP server\r\n    Use this and all future MCP servers in this project\r\n  ❯ Continue without using this MCP server\r\n\r\n  Enter to confirm · Esc to reject"
	toolsSeveralFrame = "────────────────────────────────────────────────────────────────────────────────\r\n  2 new MCP servers found in this project\r\n  Select any you wish to enable.\r\n\r\n  MCP servers may execute code or access system resources.\r\n\r\n  ❯ [✔] tools\r\n    [✔] search\r\n       Enable selected\r\n Space to select · Esc to reject all"
	// toolsSeveralConfirm is the form for several with its highlight on
	// "Enable selected", whose Enter confirms it.
	toolsSeveralConfirm = "────────────────────────────────────────────────────────────────────────────────\r\n  2 new MCP servers found in this project\r\n  Select any you wish to enable.\r\n\r\n  MCP servers may execute code or access system resources.\r\n\r\n    [✔] tools\r\n    [✔] search\r\n  ❯    Enable selected\r\n Space to select · Esc to reject all"
)

// ToolsOneFrame and ToolsSeveralFrame are the drawings for the package's
// external tests.
const (
	ToolsOneFrame       = toolsOneFrame
	ToolsSeveralFrame   = toolsSeveralFrame
	ToolsSeveralConfirm = toolsSeveralConfirm
)
