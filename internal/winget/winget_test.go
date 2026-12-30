package winget

import (
	"strings"
	"testing"
)

const upgrades = "\r   - \r   \\ \r                                                                                                                        \rName                                        Id                               Version         Available       Source\n" +
	"----------------------------------------------------------------------------------------------------------------------\n" +
	"Git                                         Git.Git                          2.52.0          2.53.0          winget\n" +
	"Microsoft Visual Studio Code (User)         Microsoft.VisualStudioCode       1.112.0         1.113.1         winget\n" +
	"微信开发者工具                              Tencent.WeixinDevTools           1.06.2          1.06.3          winget\n" +
	"A program with an extraordinarily long nam… Some.Publisher.WithAVeryLongPac… < 1.2.3         1.2.3           winget\n" +
	"4 upgrades available.\n" +
	"2 package(s) have version numbers that cannot be determined. Use --include-unknown to see all results.\n\n" +
	"The following packages have an upgrade available, but require explicit targeting for upgrade:\n" +
	"Name    Id              Version  Available Source\n" +
	"--------------------------------------------------\n" +
	"Discord Discord.Discord 1.0.9219 1.0.9220  winget\n"

func TestUpgrade(t *testing.T) {
	rows := Table(strings.Split(upgrades, "\n"), true)
	if len(rows) != 5 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	if r := rows[1]; r.Name != "Microsoft Visual Studio Code (User)" || r.ID != "Microsoft.VisualStudioCode" || r.Version != "1.112.0" || r.Available != "1.113.1" || r.Source != "winget" {
		t.Errorf("%+v", r)
	}
	if r := rows[2]; r.Name != "微信开发者工具" || r.ID != "Tencent.WeixinDevTools" || r.Available != "1.06.3" {
		t.Errorf("wide characters: %+v", r)
	}
	if r := rows[3]; !r.CutID || !r.CutName || r.ID != "Some.Publisher.WithAVeryLongPac" || r.Version != "< 1.2.3" {
		t.Errorf("shortened: %+v", r)
	}
	if r := rows[4]; r.ID != "Discord.Discord" || r.Available != "1.0.9220" {
		t.Errorf("second table: %+v", r)
	}
}

func TestSearch(t *testing.T) {
	out := `Name                 Id                          Version  Match                Source
----------------------------------------------------------------------------------------
Ollama               Ollama.Ollama               0.14.2                        winget
Open WebUI Desktop   OpenWebUI.Desktop           0.0.20   Tag: ollama          winget
Enchanted            Someone.Enchanted           1.8.0    Command: ollama      winget`
	rows := Table(strings.Split(out, "\n"), false)
	if len(rows) != 3 || rows[0].ID != "Ollama.Ollama" || rows[1].Version != "0.0.20" || rows[2].Source != "winget" || rows[0].Available != "" {
		t.Errorf("%+v", rows)
	}
	if r := Table([]string{"No package found matching input criteria."}, false); len(r) != 0 {
		t.Errorf("%+v", r)
	}
}
