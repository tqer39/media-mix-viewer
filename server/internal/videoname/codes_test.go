package videoname

import (
	"slices"
	"testing"
)

func TestCodes(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][]Written{
		"":                    nil,
		"ひみつの題名":              nil,
		"ABC-123 ひみつ.mp4":     {{"ABC-123", Sure}},
		"ABC-123 abc_123":     {{"ABC-123", Sure}},
		"abc00123":            {{"ABC-00123", Unsure}},
		"12abc-123":           {{"ABC-123", Unsure}},
		"ABC-123xyz":          {{"ABC-123", Maybe}},
		"SUNSET 100":          {{"SUNSET-100", Maybe}},
		"MOON 100":            {{"MOON-100", Sure}},
		"ABC-123 300abc00123": {{"ABC-123", Sure}, {"ABC-00123", Unsure}},
		"300abc00123 ABC-123": {{"ABC-00123", Unsure}, {"ABC-123", Sure}},
		"ＡＢＣ-123":             {{"ABC-123", Unsure}},
		"ABC‐123":             {{"ABC-123", Unsure}},
		"ABC-123 第②話":         {{"ABC-123", Unsure}},
		"ABC-123　ひみつ（前編）【x】・！": {{"ABC-123", Sure}},
	} {
		if got := Codes(name); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
