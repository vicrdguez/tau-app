package figure

import "math"

// InlineRendition returns the longest edge to request from a proportional
// downsampler. original is in source pixels; physicalWidth is the measured
// layout width times the display density. Invalid or unmeasured sizes return
// zero. The result never enlarges the source and limits the rendition to 4096
// pixels per edge and 4 Mi pixels (16 MiB at RGBA8). This is a decode target,
// not a layout size or a guard on the original image.
func InlineRendition(original Size, physicalWidth float32) int {
	w, h, target := float64(original.W), float64(original.H), float64(physicalWidth)
	if !(w >= 1 && h >= 1 && target > 0) || math.IsInf(w+h+target, 0) {
		return 0
	}
	long, short := max(w, h), min(w, h)
	areaLimit := math.Sqrt((4 << 20) * long / short)
	return int(min(long, 4096, areaLimit, math.Ceil(target*long/w)))
}
