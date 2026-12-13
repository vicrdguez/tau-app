package app

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	imagedraw "image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

var (
	nativeVisual   = flag.Bool("visual", false, "compare TestNativeScenes against checked-in native goldens")
	nativeUpdate   = flag.Bool("update", false, "explicitly regenerate passing TestNativeScenes goldens")
	nativeEvidence = flag.String("visual-out", "", "absolute directory for review PNGs; failed assertions go under rejected/")
)

func validateNativeOutput() error {
	if *nativeEvidence == "" {
		return nil
	}
	if !filepath.IsAbs(*nativeEvidence) {
		return fmt.Errorf("-visual-out must be absolute (go test runs in the package directory)")
	}
	root, err := filepath.Abs(filepath.Join("testdata", "golden"))
	if err != nil {
		return err
	}
	out := filepath.Clean(*nativeEvidence)
	if out == root || strings.HasPrefix(out, root+string(filepath.Separator)) {
		return fmt.Errorf("-visual-out must not target testdata/golden; use explicit -update")
	}
	return nil
}

func (s *nativeScene) coldConversationsEvidence() {
	s.t.Helper()
	if *nativeEvidence == "" || s.t.Failed() {
		return
	}
	path := filepath.Join(*nativeEvidence, "controls", fmt.Sprintf("%dx800", s.width), "conversations-cold.png")
	if err := writeNativePNG(path, s.tt.Image()); err != nil {
		s.t.Fatal(err)
	}
}

func (s *nativeScene) golden(name string) {
	s.t.Helper()
	s.goldenFrame(name, s.tt.Image, name != "attach-review")
}

func (s *nativeScene) goldenFrame(name string, frame func() *image.RGBA, checkFooter bool) {
	s.t.Helper()
	rel := filepath.Join(fmt.Sprintf("%dx800", s.width), name+".png")
	if !*nativeVisual && !*nativeUpdate && *nativeEvidence == "" {
		return // the focused/default test loop checks the native scene, not its raster
	}
	failed := s.t.Failed()
	if failed && *nativeEvidence == "" {
		return // never bless a bad scene, even under -update
	}
	got := frame()
	if want := image.Rect(0, 0, s.width, 800); got.Bounds() != want {
		s.t.Fatalf("raster size = %v, want %v", got.Bounds(), want)
	}
	if checkFooter {
		sample, want := got.RGBAAt(s.width/2, 799), s.variant.Color("surface.bar")
		if sample.R != want.R || sample.G != want.G || sample.B != want.B || sample.A != 255 {
			s.t.Errorf("bottom bar did not paint %s: pixel=%v want=%v", s.variant, sample, want)
			failed = true
		}
	}
	if out := *nativeEvidence; out != "" {
		if failed {
			out = filepath.Join(out, "rejected")
		}
		if err := writeNativePNG(filepath.Join(out, rel), got); err != nil {
			s.t.Fatal(err)
		}
	}
	if failed || !*nativeVisual && !*nativeUpdate {
		return
	}
	path := filepath.Join("testdata", "golden", rel)
	if *nativeUpdate {
		if err := writeNativePNG(path, got); err != nil {
			s.t.Fatal(err)
		}
		return
	}
	old, err := os.Open(path)
	if err != nil {
		s.t.Fatalf("read golden: %v (regeneration requires explicit -update)", err)
	}
	defer old.Close()
	decoded, err := png.Decode(old)
	if err != nil {
		s.t.Fatalf("decode %s: %v", path, err)
	}
	if decoded.Bounds() != got.Bounds() {
		s.t.Fatalf("%s has size %v, capture has %v", path, decoded.Bounds(), got.Bounds())
	}
	want := image.NewRGBA(got.Bounds())
	imagedraw.Draw(want, want.Bounds(), decoded, decoded.Bounds().Min, imagedraw.Src)
	if !bytes.Equal(got.Pix, want.Pix) {
		s.t.Errorf("native golden changed: %s; rerun with -visual-out /absolute/review/path and inspect before using -update", path)
	}
}

func writeNativePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".candidate-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	encodeErr := encoder.Encode(f, img)
	if err := f.Close(); err != nil {
		return err
	}
	if encodeErr != nil {
		return encodeErr
	}
	return os.Rename(f.Name(), path)
}
