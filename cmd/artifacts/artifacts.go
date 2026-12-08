package artifacts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	cobra "github.com/spf13/cobra"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	config "github.com/inference-gateway/cli/config"
	daemonhost "github.com/inference-gateway/cli/internal/daemon"
	formatting "github.com/inference-gateway/cli/internal/platform/formatting"
	projects "github.com/inference-gateway/cli/internal/projects"
)

// NewCommand groups the commands that move files between this shell and the
// computer a session runs on, through the local daemon's binding.
func NewCommand(state *runtime.State) *cobra.Command {
	command := &cobra.Command{
		Use:   "artifacts",
		Short: "List, pull and push a session's artifacts wherever the session runs",
	}
	command.AddCommand(newListCommand(state), newPullCommand(state), newPushCommand(state))
	return command
}

// clientKind is what these commands declare in their hello.
const clientKind = "cli"

// clientTimeout bounds one command's wait on the daemon.
const clientTimeout = 30 * time.Minute

func projectDirFlag(cmd *cobra.Command) (string, error) {
	dir, _ := cmd.Flags().GetString("project-dir")
	if dir == "" {
		dir = "."
	}
	return filepath.Abs(dir)
}

func addProjectDirFlag(cmd *cobra.Command) {
	cmd.Flags().String("project-dir", "", "The project the session belongs to (default: the current directory)")
}

// ask sends one request to the local daemon and returns the reply of the
// given type, or the error the reply or a RUN_ERROR carries.
func ask(cmd *cobra.Command, state *runtime.State, request map[string]any, reply string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(cmd.Context(), clientTimeout)
	defer cancel()
	client, err := daemonhost.DialLocal(ctx, state.Config(), clientKind)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	if err := client.Send(request); err != nil {
		return nil, err
	}
	frame, err := client.Next(ctx, reply)
	if err != nil {
		return nil, err
	}
	if message, _ := frame["error"].(string); message != "" {
		return nil, errors.New(message)
	}
	return frame, nil
}

func listFrame(projectDir, id string) map[string]any {
	return map[string]any{"type": "list_artifacts", "project_dir": projectDir, "id": id}
}

func pullFrame(projectDir, id, name string) map[string]any {
	return map[string]any{"type": "read_artifact", "project_dir": projectDir, "id": id, "name": name}
}

// pushFrame reads the file into one write_download frame, refusing a file over
// maxBytes here instead of letting the daemon refuse it after the upload.
func pushFrame(projectDir, id, path string, maxBytes int64) (map[string]any, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a folder, push one file", path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s is %s, over the %s daemon.max_download_mb allows", filepath.Base(path), formatting.FormatBytes(info.Size()), formatting.FormatBytes(maxBytes))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return map[string]any{"type": "write_download", "project_dir": projectDir, "id": id, "name": filepath.Base(path), "data": base64.StdEncoding.EncodeToString(data)}, nil
}

// savePath splits where a pulled file goes into its folder and file name: the
// downloads folder by default, out itself when out is a folder, else out's
// folder and base name.
func savePath(out, name string) (string, string) {
	if out == "" {
		return filepath.Join(config.UserArtifactsDir(), projects.DownloadsDirName), name
	}
	if info, err := os.Stat(out); err == nil && info.IsDir() {
		return out, name
	}
	return filepath.Dir(out), filepath.Base(out)
}

func newListCommand(state *runtime.State) *cobra.Command {
	command := &cobra.Command{
		Use:          "list <session-id>",
		Short:        "List the session's artifacts and the uploads staged on its computer",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			projectDir, err := projectDirFlag(cmd)
			if err != nil {
				return err
			}
			frame, err := ask(cmd, state, listFrame(projectDir, args[0]), "artifacts")
			if err != nil {
				return err
			}
			if format, _ := cmd.Flags().GetString("format"); format == "json" {
				return output.PrintJSON(cmd.OutOrStdout(), frame["artifacts"])
			}
			printTable(cmd.OutOrStdout(), frame["artifacts"])
			return nil
		},
	}
	addProjectDirFlag(command)
	output.AddFormatFlag(command, "text", "json")
	return command
}

func printTable(w io.Writer, artifacts any) {
	listed, _ := artifacts.([]any)
	if len(listed) == 0 {
		_, _ = fmt.Fprintln(w, "No artifacts.")
		return
	}
	table := output.NewRenderer().NewListTable("Name", "Size", "Modified")
	for _, item := range listed {
		artifact, _ := item.(map[string]any)
		size, _ := artifact["size"].(float64)
		modified, _ := artifact["modified_at"].(string)
		table.Row(fmt.Sprint(artifact["name"]), formatting.FormatBytes(int64(size)), modified)
	}
	_, _ = fmt.Fprintln(w, table.Render())
}

func newPullCommand(state *runtime.State) *cobra.Command {
	command := &cobra.Command{
		Use:          "pull <session-id> <name>",
		Short:        "Save one of the session's artifacts on this machine",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			projectDir, err := projectDirFlag(cmd)
			if err != nil {
				return err
			}
			frame, err := ask(cmd, state, pullFrame(projectDir, args[0], args[1]), "artifact")
			if err != nil {
				return err
			}
			encoded, _ := frame["data"].(string)
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return err
			}
			out, _ := cmd.Flags().GetString("out")
			dir, name := savePath(out, args[1])
			path, err := projects.WriteArtifact(dir, name, data)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), path)
			return nil
		},
	}
	addProjectDirFlag(command)
	command.Flags().String("out", "", "Where to save the file, a folder or a file path (default: ~/.infer/artifacts/downloads/)")
	return command
}

func newPushCommand(state *runtime.State) *cobra.Command {
	command := &cobra.Command{
		Use:          "push <session-id> <file>",
		Short:        "Send a file to the downloads folder of the computer the session runs on",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			projectDir, err := projectDirFlag(cmd)
			if err != nil {
				return err
			}
			request, err := pushFrame(projectDir, args[0], args[1], state.Config().Daemon.MaxDownloadBytes())
			if err != nil {
				return err
			}
			frame, err := ask(cmd, state, request, "download_written")
			if err != nil {
				return err
			}
			size, _ := frame["size"].(float64)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%v (%s)\n", frame["path"], formatting.FormatBytes(int64(size)))
			return nil
		},
	}
	addProjectDirFlag(command)
	return command
}
