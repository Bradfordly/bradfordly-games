package agent_test

import (
	"os"
	"slices"
	"strconv"
	"testing"
)

const hytaleRecord = `{"v":1,"values":{"maxPlayers":8.0,"allowOp":true}}`

func TestPrepareWritesEnvFileAndPatches(t *testing.T) {
	t.Run("Hytale", func(t *testing.T) {
		h := newHytaleHost(t, hytaleRecord)
		h.run(t, "", "prepare", "hytale").assertSucceeds(t)

		h.assertEnvFile(t, `AUTO_UPDATE=1
ENABLE_SERVER_BACKUP=0
ENABLE_WORLD_BACKUP=0
HYTALE_API_AUTH=1
HYTALE_DISABLE_UPDATES=1
PATCHLINE=release
STARTUP=java -Xms128M -XX:MaxRAMPercentage=75 -jar HytaleServer.jar --bind 0.0.0.0:5520 --assets ../Assets.zip
USE_AOT_CACHE=1
ALLOW_OP=1
IGNORE_BROKEN_MODS=0
`)
		if len(h.sandboxes) != 1 {
			t.Fatalf("systemd-run ran %d times, want 1", len(h.sandboxes))
		}
		wantArgs := []string{
			"--pipe", "--wait", "--collect", "--uid=" + strconv.Itoa(os.Getuid()), "--gid=" + strconv.Itoa(os.Getgid()),
			"-p", "NoNewPrivileges=yes", "-p", "PrivateNetwork=yes", "-p", "ProtectSystem=strict",
			"-p", "ReadWritePaths=/srv/games/hytale", "-p", "MemoryMax=256M", "-p", "RuntimeMaxSec=30",
			"/usr/local/lib/bradfordly-games/game-agent", "write-file", "/srv/games/hytale", "Server/config.json",
		}
		if got := h.sandboxes[0].args; !slices.Equal(got, wantArgs) {
			t.Errorf("systemd-run got  %q\nwant %q", got, wantArgs)
		}
		const wantPatch = `[{"key":"serverName","pointer":"/ServerName","value":"Bradfordly Hytale"},` +
			`{"key":"motd","pointer":"/MOTD","value":""},` +
			`{"key":"maxPlayers","pointer":"/MaxPlayers","value":8},` +
			`{"key":"password","pointer":"/Password","value":""},` +
			`{"key":"gameMode","pointer":"/Defaults/GameMode","value":"Adventure"},` +
			`{"key":"viewRadius","pointer":"/MaxViewRadius","value":12}]`
		if got := h.sandboxes[0].stdin; got != wantPatch {
			t.Errorf("the patch is %s\nwant %s", got, wantPatch)
		}
	})

	t.Run("a package with every kind of env setting", func(t *testing.T) {
		h := newHost(t)
		h.parameters["/bradfordly-games/packages/made-up"] = ownedByTest(t, madeUpProjection)
		h.parameters["/bradfordly-games/servers/made-up"] = `{"v":1,"values":{"slots":1e1,"rate":0.50,"pvp":true,"motd":"a b=\"c\""}}`
		h.parameters["/bradfordly-games/secrets/made-up/rconPassword"] = hunter2
		h.run(t, "", "prepare", "made-up").assertSucceeds(t)

		h.assertEnvFile(t, `EULA=TRUE
SLOTS=10
RATE=0.5
PVP=true
MOTD=a b="c"
RCON_PASSWORD=hunter2-SECRET
`)
		if len(h.sandboxes) != 0 {
			t.Errorf("systemd-run ran for a package without managed files")
		}
	})
}

// madeUpProjection has every kind of env setting. rconPassword is a required secret and licenceKey
// an optional one. Its file has no managed key.
const madeUpProjection = `{
	"id": "made-up",
	"runtime": { "dataOwner": { "uid": 1001, "gid": 1001 }, "env": { "EULA": "TRUE" } },
	"files": [{ "id": "unmanaged", "path": "server.json", "format": "json" }],
	"settings": [
		{ "key": "slots", "target": { "env": "SLOTS" }, "schema": { "type": "integer", "default": 4 } },
		{ "key": "rate", "target": { "env": "RATE" }, "schema": { "type": "number", "default": 1 } },
		{ "key": "pvp", "target": { "env": "PVP" }, "schema": { "type": "boolean", "default": false } },
		{ "key": "motd", "target": { "env": "MOTD" }, "schema": { "type": "string", "maxLength": 64, "default": "" } },
		{ "key": "rconPassword", "secret": true, "required": true, "target": { "env": "RCON_PASSWORD" },
			"schema": { "type": "string", "minLength": 12, "maxLength": 64 } },
		{ "key": "licenceKey", "secret": true, "target": { "env": "LICENCE_KEY" },
			"schema": { "type": "string", "minLength": 4, "maxLength": 64 } }
	]
}`

func (h *host) assertEnvFile(t *testing.T, want string) {
	t.Helper()
	const name = "/run/bradfordly-games/game.env"
	if got := readFile(t, h.path(name)); got != want {
		t.Errorf("game.env is\n%s\nwant\n%s", got, want)
	}
	h.assertMode(t, name, 0o600)
}

func (h *host) assertMode(t *testing.T, name string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(h.path(name))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != want {
		t.Errorf("%s has mode %v, want %v", name, info.Mode(), want)
	}
}
