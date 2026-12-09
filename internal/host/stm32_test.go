package host

import "testing"

func TestParseSTInfo(t *testing.T) {
	out := `Found 2 stlink programmers
  version:    V2J37S26
  serial:     0667ff554975495067025641
  flash:      524288 (pagesize: 16384)
  sram:       131072
  chipid:     0x0413
  dev-type:   STM32F4x5_F4x7
  version:    V3J7M2
  serial:     002A00000000
  flash:      0 (pagesize: 0)
  sram:       0
  chipid:     0x000
  dev-type:   unknown
`
	ps := parseSTInfo(out)
	if len(ps) != 2 || ps[0].Serial != "0667FF554975495067025641" || ps[0].ChipID != 0x413 || ps[0].DevType != "STM32F4x5_F4x7" || ps[1].ChipID != 0 {
		t.Fatalf("%+v", ps)
	}
	if stm32Targets[ps[0].ChipID] != "stm32f4x" {
		t.Fatal("F4 mapping")
	}
	if !isSTLink("0483", "374B") || isSTLink("046d", "374b") {
		t.Fatal("isSTLink")
	}
	for _, f := range STM32Families {
		found := false
		for _, v := range stm32Targets {
			found = found || v == f
		}
		if !found {
			t.Errorf("family %s has no chip ids", f)
		}
	}
}
