package domain

import "fmt"

const (
	ZoneDeepFreeze = "DEEP_FREEZE"
	ZoneFrozen     = "FROZEN"
	ZoneChilled    = "CHILLED"
	ZoneStaging    = "STAGING"
)

// 冻品允许放入更低温冷间（冷冻品进深冷可以），反之禁止；月台不允许上架。
var zoneRank = map[string]int{ZoneChilled: 1, ZoneFrozen: 2, ZoneDeepFreeze: 3}

func CheckZone(skuZone, roomZone string) error {
	need, ok1 := zoneRank[skuZone]
	have, ok2 := zoneRank[roomZone]
	if !ok1 || !ok2 {
		return fmt.Errorf("温区非法: 商品 %s / 冷间 %s", skuZone, roomZone)
	}
	if skuZone == ZoneChilled && roomZone != ZoneChilled {
		return fmt.Errorf("保鲜品不可放入 %s 冷间（会冻伤）", roomZone)
	}
	if have < need {
		return fmt.Errorf("商品要求 %s，目标冷间为 %s，禁止上架（化冻风险）", skuZone, roomZone)
	}
	return nil
}

// CenterTempAlarm 入库中心温度质检：冻品 > -12℃、保鲜品 > 8℃ 需主管授权。
func CenterTempAlarm(skuZone string, centerTempC float64) bool {
	switch skuZone {
	case ZoneFrozen, ZoneDeepFreeze:
		return centerTempC > -12
	case ZoneChilled:
		return centerTempC > 8
	}
	return false
}
