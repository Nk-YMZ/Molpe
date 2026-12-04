// 音质等级的中文标签。

package ui

func qualityLabel(q string) string {
	switch q {
	case "standard":
		return "标准"
	case "higher":
		return "较高"
	case "exhigh":
		return "极高"
	case "lossless":
		return "无损"
	case "hires":
		return "Hi-Res"
	default:
		return q
	}
}
