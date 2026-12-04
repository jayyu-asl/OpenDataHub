package ui_test

import (
	"os/exec"
	"strings"
	"testing"
)

const translationProbe = `
const fs = require("node:fs");
const directory = process.argv[1];
const source = fs.readFileSync(directory + "/i18n.js", "utf8");
new Function(source)();
const translate = globalThis.odhI18n.translate;
const english = { "shell.title": "OpenDataHub Manager", "only.english": "English only" };
const chinese = { "shell.title": "OpenDataHub 管理器" };
const cases = [
  [translate({ en: english, zh: chinese }, "zh", "shell.title"), "OpenDataHub 管理器"],
  [translate({ en: english, zh: chinese }, "en", "shell.title"), "OpenDataHub Manager"],
  [translate({ en: english, zh: chinese }, "zh", "only.english"), "English only"],
  [translate({ en: english, zh: chinese }, "zh", "absent.key"), "absent.key"],
  [translate({ en: english }, "zh", "only.english"), "English only"]
];
for (const entry of cases) {
  if (entry[0] !== entry[1]) {
    console.error(JSON.stringify({ got: entry[0], want: entry[1] }));
    process.exit(1);
  }
}
console.log("ok");
`

func TestTranslationFallsBackToEnglishWhenAKeyIsMissing(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is not on PATH: the shell translation fallback is exercised with node, a test-time tool this repository already requires for scripts/check.sh")
	}

	output, err := exec.Command(node, "-e", translationProbe, shellDirectory).CombinedOutput()
	if err != nil {
		t.Fatalf("the shell translation does not fall back to English: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "ok") {
		t.Fatalf("probe output = %s", output)
	}
}
