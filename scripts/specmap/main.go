// Command specmap lists registration metadata without opening a service,
// loading a user's configuration, or contacting a Hub.
package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/cli"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/server"
	"github.com/patrick-1984/ai-minion/internal/mcp"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

func includes(group []ops.Op, name string) bool {
	return slices.ContainsFunc(group, func(o ops.Op) bool { return o.Name == name })
}

func main() {
	standard, desktop := mcp.DefaultOps(), mcp.ClaudeAppOps()
	for _, o := range ops.All() {
		if o.SchedulerOnly {
			fmt.Printf("scheduler:%s\t%s actions=%v mutates=%t %s -> %s\n", o.Name, o.Scope, o.Actions, o.Mutates, o.Args, o.Result)
			continue
		}
		fmt.Printf("op:%s\t%s %s actions=%v write=%t mutates=%t sessionOnly=%t stream=%t unreleased=%t defaultMCP=%t desktopMCP=%t %s -> %s\n", o.Name, o.Scope, strings.Join(o.RESTMethods(), ","), o.Actions, o.Write, o.Mutates, o.SessionOnly, o.Stream, o.Unreleased, includes(standard, o.Name), includes(desktop, o.Name), o.Args, o.Result)
	}
	root := cli.NewRoot()
	queue := root.Commands()
	for i := 0; i < len(queue); i++ {
		cmd := queue[i]
		queue = append(queue, cmd.Commands()...)
		path := strings.TrimPrefix(cmd.CommandPath(), root.Name()+" ")
		fmt.Printf("cli:%s\trunnable=%t hidden=%t aliases=%v\n", path, cmd.Runnable(), cmd.Hidden, cmd.Aliases)
	}
	for _, s := range config.Default.All() {
		fmt.Printf("setting:%s\t%s secret=%t supervisor=%t flag=%t\n", s.Key, s.Scope, s.Secret, s.SupervisorOnly, s.HasFlag())
	}
	modules("hub", server.DefaultRegistry.Names())
	modules("worker", agent.DefaultRegistry.Names())
	modules("prestart", agent.DefaultRegistry.PreStartNames())
	modules("desktop", agent.NewClaudeRegistry().Names())
}

func modules(kind string, names []string) {
	for i, name := range names {
		fmt.Printf("%s:%s\torder=%d\n", kind, name, i+1)
	}
}
