package swarm

import (
	"cmp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

var (
	taskSorts   = []string{"service", "name", "node", "state", "desiredState", "created", "updated"}
	taskHeaders = []string{"ID", "NAME", "IMAGE", "NODE", "STATE", "WANTED", "UPDATED", "ERROR"}
)

func newTasksCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tasks",
		Aliases: []string{"task"},
		Short:   "See the tasks that run swarm services",
	}
	cmd.AddCommand(newListCmd(listSpec[types.SwarmTaskSummary]{
		use:      "list",
		short:    "List the tasks of every service",
		resource: "tasks",
		endpoint: agentEndpoint(clitypes.SwarmTasks),
		sorts:    taskSorts,
		headers:  taskHeaders,
		row:      taskRow,
	}))
	return cmd
}

func taskRow(task types.SwarmTaskSummary) []string {
	image, _, _ := strings.Cut(task.Image, "@")
	return []string{
		task.ID[:min(len(task.ID), 12)],
		task.Name,
		image,
		cmp.Or(task.NodeName, task.NodeID[:min(len(task.NodeID), 12)]),
		task.CurrentState,
		task.DesiredState,
		task.UpdatedAt.Format(time.RFC3339),
		task.Error,
	}
}
