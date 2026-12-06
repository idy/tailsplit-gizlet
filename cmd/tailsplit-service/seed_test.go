package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// rayuiZH are rayui's own Chinese words: hints, dialogs and the keyboard.
var rayuiZH = []string{"选择", "返回", "调整", "切换", "取消", "确定", "空格", "完成", "删除", "浏览"}

// TestSettingsProgramSeedsEveryChineseCharacter checks that SEED_ZH in the
// settings program holds every character of the Chinese labels, so the
// handheld never rebuilds its font atlas while the page is open.
func TestSettingsProgramSeedsEveryChineseCharacter(t *testing.T) {
	source, err := os.ReadFile("../../settings/src/app.rs")
	if err != nil {
		t.Fatal(err)
	}
	seed := regexp.MustCompile(`pub const SEED_ZH: &str = "([^"]*)";`).FindSubmatch(source)
	if seed == nil {
		t.Fatal("settings/src/app.rs has no SEED_ZH")
	}
	var labels []string
	for _, t2 := range texts {
		labels = append(labels, t2[1])
	}
	for _, t2 := range errorTexts {
		labels = append(labels, t2[1])
	}
	for _, m := range regexp.MustCompile(`tr\("[^"]*", "([^"]*)"\)`).FindAllSubmatch(source, -1) {
		labels = append(labels, string(m[1]))
	}
	labels = append(labels, rayuiZH...)
	var want []rune
	for _, label := range labels {
		for _, r := range label {
			if r > 0x7f && !slices.Contains(want, r) {
				want = append(want, r)
			}
		}
	}
	slices.Sort(want)
	var missing []rune
	for _, r := range want {
		if !strings.ContainsRune(string(seed[1]), r) {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("SEED_ZH lacks %q; set it to:\n%s", string(missing), string(want))
	}
}
