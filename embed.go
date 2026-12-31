package main

import (
	"embed"
	"kool-dev/kool/commands"
	"kool-dev/kool/core/automate"
	"kool-dev/kool/core/presets"
	"kool-dev/kool/services/agents"
)

//go:embed presets/* templates/* guide/* skills/kool-mcp/SKILL.md
var source embed.FS

//go:embed recipes/*
var recipes embed.FS

func init() {
	commands.SetCatalog(source, recipes)
	presets.SetSource(source)
	agents.SetSource(source)
	automate.SetRecipesSource(recipes)
}
