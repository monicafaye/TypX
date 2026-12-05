package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssetDir(t *testing.T) {
	t.Parallel()
	// Test AssetDir
	entries, err := AssetDir("syntax")
	assert.NoError(t, err)
	assert.Contains(t, entries, "typst.yaml")
	assert.Contains(t, entries, "bibtex.yaml")
	assert.True(t, len(entries) > 5)

	helpEntries, err := AssetDir("help")
	assert.NoError(t, err)
	assert.Contains(t, helpEntries, "typst.md")
	assert.Contains(t, helpEntries, "help.md")
	assert.Contains(t, helpEntries, "commands.md")
	assert.Contains(t, helpEntries, "defaultkeys.md")
	assert.Contains(t, helpEntries, "options.md")

	colorEntries, err := AssetDir("colorschemes")
	assert.NoError(t, err)
	assert.Contains(t, colorEntries, "catppuccin-mocha.micro")
	assert.Contains(t, colorEntries, "catppuccin-latte.micro")
	assert.Contains(t, colorEntries, "github-dark.micro")
	assert.Contains(t, colorEntries, "github-light.micro")
	assert.Contains(t, colorEntries, "tokyo-night.micro")
	assert.Contains(t, colorEntries, "nord.micro")
	assert.Contains(t, colorEntries, "rose-pine.micro")
	assert.Contains(t, colorEntries, "rose-pine-dawn.micro")
	assert.Contains(t, colorEntries, "kanagawa.micro")
	assert.Contains(t, colorEntries, "everforest-dark.micro")
	assert.Contains(t, colorEntries, "everforest-light.micro")
	assert.Contains(t, colorEntries, "gruvbox-light.micro")
	assert.Contains(t, colorEntries, "solarized-light.micro")
	assert.NotContains(t, colorEntries, "typx-dark.micro")
	assert.NotContains(t, colorEntries, "typx-light.micro")

	_, err = AssetDir("templates")
	assert.Error(t, err)

	data, err := Asset("help/typst.md")
	assert.NoError(t, err)
	assert.Contains(t, string(data), "TypX")

	prefixedData, err := Asset("runtime/help/typst.md")
	assert.NoError(t, err)
	assert.Equal(t, data, prefixedData)
}

func TestSyntaxHeadersPresentAndFresh(t *testing.T) {
	t.Parallel()
	entries, err := AssetDir("syntax")
	require.NoError(t, err)

	embedded := make(map[string]bool, len(entries))
	for _, name := range entries {
		embedded[name] = true
	}

	yamls, err := filepath.Glob(filepath.Join("syntax", "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, yamls)

	for _, yamlPath := range yamls {
		hdrName := strings.TrimSuffix(filepath.Base(yamlPath), ".yaml") + ".hdr"
		if !embedded[hdrName] {
			t.Errorf("missing embedded syntax header %q for %s; run `go generate ./runtime`", hdrName, yamlPath)
			continue
		}
		yamlInfo, err := os.Stat(yamlPath)
		require.NoError(t, err)
		hdrInfo, err := os.Stat(filepath.Join("syntax", hdrName))
		if err != nil {
			t.Errorf("missing generated syntax header %s on disk; run `go generate ./runtime`", hdrName)
			continue
		}
		if hdrInfo.ModTime().Before(yamlInfo.ModTime()) {
			t.Errorf("stale syntax header %s (older than %s); run `go generate ./runtime`", hdrName, yamlPath)
		}
	}
}

func TestBundledLuaPluginInvariants(t *testing.T) {
	t.Parallel()

	// autoclose.lua must yield to TypX smartPairs on .typ buffers.
	autoclose, err := Asset("plugins/autoclose/autoclose.lua")
	require.NoError(t, err)
	assert.Contains(t, string(autoclose), `typst.smartPairs`, "autoclose.lua must check typst.smartPairs to yield on Typst buffers")

	// filemanager.lua must use LocFromVisual for click coordinates.
	fm, err := Asset("plugins/filemanager/filemanager.lua")
	require.NoError(t, err)
	assert.Contains(t, string(fm), "LocFromVisual", "filemanager.lua must map visual click coordinates via LocFromVisual")

	// Any bundled Lua plugin calling os.Create must close the returned handle (prevents Windows file locks).
	pluginDirs, err := AssetDir("plugins")
	require.NoError(t, err)
	for _, dir := range pluginDirs {
		files, err := AssetDir("plugins/" + dir)
		require.NoError(t, err)
		for _, f := range files {
			if !strings.HasSuffix(f, ".lua") {
				continue
			}
			src, err := Asset("plugins/" + dir + "/" + f)
			require.NoError(t, err)
			text := string(src)
			if strings.Contains(text, ".Create(") {
				assert.Contains(t, text, ":Close()", "plugins/%s/%s calls Create() without :Close()", dir, f)
			}
		}
	}
}
