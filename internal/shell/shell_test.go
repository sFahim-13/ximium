package shell

import "testing"

func TestSplitCommand(t *testing.T) {
	on := map[string]bool{`C:\Program Files\Foo Bar\un.exe`: true, `C:\a\b`: true, `C:\a b`: true}
	ex := func(p string) bool { return on[p] }
	for in, want := range map[string][2]string{
		`"C:\Program Files\X\unins000.exe" /SILENT`: {`C:\Program Files\X\unins000.exe`, `/SILENT`},
		`"C:\X\u.exe"`:                          {`C:\X\u.exe`, ``},
		`C:\Program Files\Foo Bar\un.exe /S /x`: {`C:\Program Files\Foo Bar\un.exe`, `/S /x`},
		`C:\Program Files\Foo Bar\un.exe`:       {`C:\Program Files\Foo Bar\un.exe`, ``},
		`MsiExec.exe /X{A-B}`:                   {`MsiExec.exe`, `/X{A-B}`},
		`rundll32 foo.dll,Bar`:                  {`rundll32`, `foo.dll,Bar`},
		`"C:\X\Update.exe" --uninstall -s`:      {`C:\X\Update.exe`, `--uninstall -s`},
	} {
		if e, a := SplitCommand(in, ex); e != want[0] || a != want[1] {
			t.Errorf("%s: %q %q", in, e, a)
		}
	}
}

func TestCommandLine(t *testing.T) {
	if got := CommandLine([]string{`C:\a b\x.bat`, "run", "qwen3:8b"}); got != `"C:\a b\x.bat" run qwen3:8b` {
		t.Error(got)
	}
}

func TestTabLine(t *testing.T) {
	got := Tab{Cmd: []string{`C:\Program Files\x\tool.exe`, "--help"}, Note: "Hold is on.", Set: map[string]string{"B": "0", "A": "-1"}}.line()
	want := `set A=-1& set B=0& echo Hold is on.& "C:\Program Files\x\tool.exe" --help`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := (Tab{Cmd: []string{"node"}}).line(); got != "node" {
		t.Error(got)
	}
}
