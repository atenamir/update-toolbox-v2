package dbbackup

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

var dockerContainerID = regexp.MustCompile("^[0-9a-f]{64}$")

func cleanupImportContainer(ctx context.Context, docker, label string) error {
	list := func() ([]string, error) {
		c := exec.CommandContext(ctx, docker, "container", "ls", "-a", "--no-trunc", "--filter", "label="+label, "--format", "{{.ID}}")
		workflow.ConfigureLocalProcess(c)
		c.WaitDelay = 2 * time.Second
		out, err := c.Output()
		if err != nil {
			return nil, errors.New("cannot verify import container inventory")
		}
		ids := strings.Fields(string(out))
		if len(ids) > 1 {
			return nil, errors.New("ambiguous import container identity")
		}
		for _, id := range ids {
			if !dockerContainerID.MatchString(id) {
				return nil, errors.New("invalid import container identity")
			}
		}
		return ids, nil
	}
	ids, err := list()
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	// Revalidate the exact ID returned by the unique invocation-label filter.
	c := exec.CommandContext(ctx, docker, "container", "rm", "-f", ids[0])
	workflow.ConfigureLocalProcess(c)
	c.WaitDelay = 2 * time.Second
	if err := c.Run(); err != nil {
		if remaining, listErr := list(); listErr == nil && len(remaining) == 0 {
			return nil
		}
		return errors.New("import container cleanup not verified")
	}
	remaining, err := list()
	if err != nil || len(remaining) != 0 {
		return errors.New("import container still present or unverifiable")
	}
	return nil
}
