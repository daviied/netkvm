package host

import (
	"bufio"
	"strconv"
	"strings"
)

// ST-Link USB product ids (vendor 0483).
var stlinkPIDs = map[string]bool{"3744": true, "3748": true, "374a": true, "374b": true, "374d": true,
	"374e": true, "374f": true, "3752": true, "3753": true, "3754": true, "3757": true}

func isSTLink(vid, pid string) bool {
	return strings.EqualFold(vid, "0483") && stlinkPIDs[strings.ToLower(pid)]
}

// stm32Targets maps the STM32 DEV_ID (DBGMCU_IDCODE[11:0]) to an OpenOCD
// target config (target/<name>.cfg).
var stm32Targets = map[int]string{
	0x440: "stm32f0x", 0x442: "stm32f0x", 0x444: "stm32f0x", 0x445: "stm32f0x", 0x448: "stm32f0x",
	0x410: "stm32f1x", 0x412: "stm32f1x", 0x414: "stm32f1x", 0x418: "stm32f1x", 0x420: "stm32f1x", 0x428: "stm32f1x", 0x430: "stm32f1x",
	0x411: "stm32f2x",
	0x422: "stm32f3x", 0x432: "stm32f3x", 0x438: "stm32f3x", 0x439: "stm32f3x", 0x446: "stm32f3x",
	0x413: "stm32f4x", 0x419: "stm32f4x", 0x421: "stm32f4x", 0x423: "stm32f4x", 0x431: "stm32f4x", 0x433: "stm32f4x",
	0x434: "stm32f4x", 0x441: "stm32f4x", 0x458: "stm32f4x", 0x463: "stm32f4x",
	0x449: "stm32f7x", 0x451: "stm32f7x", 0x452: "stm32f7x",
	0x456: "stm32g0x", 0x460: "stm32g0x", 0x466: "stm32g0x", 0x467: "stm32g0x",
	0x468: "stm32g4x", 0x469: "stm32g4x", 0x479: "stm32g4x",
	0x450: "stm32h7x", 0x480: "stm32h7x", 0x483: "stm32h7x",
	0x417: "stm32l0", 0x425: "stm32l0", 0x447: "stm32l0", 0x457: "stm32l0",
	0x416: "stm32l1", 0x427: "stm32l1", 0x429: "stm32l1", 0x436: "stm32l1", 0x437: "stm32l1",
	0x415: "stm32l4x", 0x435: "stm32l4x", 0x461: "stm32l4x", 0x462: "stm32l4x", 0x464: "stm32l4x", 0x470: "stm32l4x", 0x471: "stm32l4x",
	0x472: "stm32l5x",
	0x481: "stm32u5x", 0x482: "stm32u5x",
	0x494: "stm32wbx", 0x495: "stm32wbx", 0x496: "stm32wbx",
	0x497: "stm32wlx",
}

// STM32Families are the OpenOCD targets offered in the web UI.
var STM32Families = []string{"stm32f0x", "stm32f1x", "stm32f2x", "stm32f3x", "stm32f4x", "stm32f7x", "stm32g0x",
	"stm32g4x", "stm32h7x", "stm32l0", "stm32l1", "stm32l4x", "stm32l5x", "stm32u5x", "stm32wbx", "stm32wlx"}

type stProbe struct {
	Serial  string
	ChipID  int
	DevType string
}

// parseSTInfo reads `st-info --probe` output.
func parseSTInfo(out string) []stProbe {
	var ps []stProbe
	var cur *stProbe
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "serial":
			ps = append(ps, stProbe{Serial: strings.ToUpper(v)})
			cur = &ps[len(ps)-1]
		case "chipid":
			if cur != nil {
				if n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(v), "0x"), 16, 32); err == nil {
					cur.ChipID = int(n) & 0xFFF
				}
			}
		case "dev-type":
			if cur != nil {
				cur.DevType = v
			}
		}
	}
	return ps
}
