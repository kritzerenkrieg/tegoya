package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kritzerenkrieg/tegoya/internal/control"
)

// cmdMCP is the MCP server Claude Code starts for tegoya's own tools. It
// holds no secrets: every call goes to the daemon's control socket.
func cmdMCP(args []string, stderr io.Writer) int {
	sock := os.Getenv("TEGOYA_SOCKET")
	if sock == "" || len(args) > 0 {
		fmt.Fprintln(stderr, "tegoya mcp is started by Claude Code with TEGOYA_SOCKET set")
		return 2
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "tegoya", Version: version}, nil)
	call := func(ctx context.Context, endpoint string, r control.Request) (*mcp.CallToolResult, any, error) {
		info, err := control.Call(ctx, sock, endpoint, r)
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: info}}}, nil, nil
	}

	type sendMessageIn struct {
		Text string `json:"text" jsonschema:"the message, in Markdown"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "send_message",
		Description: "Send the owner a Telegram message right away, before your final answer: for progress on long work, or a question. Your final answer is sent anyway; do not repeat it here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendMessageIn) (*mcp.CallToolResult, any, error) {
		return call(ctx, "send_message", control.Request{Text: in.Text})
	})

	type sendFileIn struct {
		Path    string `json:"path" jsonschema:"absolute path of the file on this machine"`
		Caption string `json:"caption,omitempty" jsonschema:"optional short caption"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "send_file",
		Description: "Send the owner a file from this machine on Telegram. JPEG, PNG and WebP images up to 10 MB show as photos; anything else up to 50 MB is sent as a file.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendFileIn) (*mcp.CallToolResult, any, error) {
		return call(ctx, "send_file", control.Request{Path: in.Path, Caption: in.Caption})
	})

	type reactIn struct {
		Emoji     string `json:"emoji" jsonschema:"one emoji Telegram allows as a reaction, such as 👍 ❤ 🔥 👀 🎉 😁 🤔 👌 🙏; empty removes the reaction"`
		MessageID int64  `json:"message_id,omitempty" jsonschema:"optional; default is the owner's message you are working on"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "react",
		Description: "Put an emoji reaction on the owner's Telegram message, by default the one you are working on.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in reactIn) (*mcp.CallToolResult, any, error) {
		return call(ctx, "react", control.Request{Emoji: in.Emoji, MessageID: in.MessageID})
	})

	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(stderr, "tegoya mcp:", err)
		return 1
	}
	return 0
}
