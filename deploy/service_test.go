package deploy

import (
	"os"
	"strings"
	"testing"
)

func TestSystemdServiceProductionPolicy(t *testing.T) {
	data, err := os.ReadFile("komari-disky-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	unit := string(data)
	for _, required := range []string{
		"After=network-online.target",
		"WorkingDirectory=@INSTALL_DIR@",
		"ExecStart=@INSTALL_DIR@/komari-disky-agent --config @CONFIG_PATH@",
		"Restart=always",
		"RestartSec=5s",
		"StartLimitIntervalSec=60",
		"StartLimitBurst=10",
		"TimeoutStopSec=30s",
		"WantedBy=multi-user.target",
	} {
		if !strings.Contains(unit, required) {
			t.Errorf("service template is missing %q", required)
		}
	}

	unitSection := strings.SplitN(unit, "[Service]", 2)[0]
	if !strings.Contains(unitSection, "StartLimitIntervalSec=") || !strings.Contains(unitSection, "StartLimitBurst=") {
		t.Error("systemd start-limit directives must be in the [Unit] section")
	}
}
