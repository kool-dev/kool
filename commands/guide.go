package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"kool-dev/kool/core/shell"
)

var bundled, recipesFS fs.FS

func SetCatalog(files, recipes fs.FS) { bundled, recipesFS = files, recipes }

var topics = []string{"overview", "services", "scripts", "workspaces", "proxy", "cloud", "mcp", "skill"}

const skillPath = "skills/kool-mcp/SKILL.md"

func guide(topic string) (map[string]any, error) {
	if topic == "" {
		topic = "overview"
	}
	if topic == "list" {
		var rows []map[string]string
		for _, id := range topics {
			item, err := guide(id)
			if err != nil {
				return nil, err
			}
			title, _, _ := strings.Cut(item["text"].(string), "\n")
			if id == "skill" {
				title = "Bundled agent instructions"
			}
			rows = append(rows, map[string]string{"id": id, "summary": title})
		}
		return map[string]any{"topics": rows}, nil
	}
	if !slices.Contains(topics, topic) {
		return nil, errors.New("unknown topic; run kool guide list")
	}
	file := "guide/" + topic
	if topic == "skill" {
		file = skillPath
	}
	body, err := fs.ReadFile(bundled, file)
	if err != nil {
		return nil, err
	}
	return map[string]any{"topic": topic, "text": strings.TrimSuffix(string(body), "\n")}, nil
}

func installSkill(text string) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Dir(".agents/" + skillPath)
	if err = root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := root.OpenFile(".agents/"+skillPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(file, text)
	return errors.Join(err, file.Close())
}

func addGuides(root *cobra.Command) {
	for _, item := range []struct{ use, desc string }{
		{"guide [TOPIC|list]", "Read offline task guides or list topics"},
		{"skill [install]", "Print or install the bundled Kool MCP agent skill"},
	} {
		machine := false
		cmd := &cobra.Command{Use: item.use, Short: item.desc, Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			topic := "overview"
			if len(args) > 0 {
				topic = args[0]
			}
			if cmd.Name() == "skill" {
				if len(args) > 0 && args[0] != "install" {
					return errors.New("use kool skill [install]")
				}
				topic = "skill"
			}
			data, err := guide(topic)
			if err != nil {
				return err
			}
			if cmd.Name() == "skill" && len(args) > 0 {
				if err = installSkill(data["text"].(string)); err != nil {
					return err
				}
				data = map[string]any{"path": ".agents/" + skillPath}
			}
			if machine || shell.NewShell().IsJSONOutput() {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(data)
			}
			if rows, ok := data["topics"].([]map[string]string); ok {
				for _, row := range rows {
					if _, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", row["id"], row["summary"]); err != nil {
						return err
					}
				}
			} else if data["path"] != nil {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), data["path"])
			} else {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), data["text"])
			}
			return err
		}}
		cmd.Flags().BoolVar(&machine, "json", false, "Return structured JSON")
		root.AddCommand(cmd)
	}
}
