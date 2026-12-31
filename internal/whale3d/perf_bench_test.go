package whale3d_test

import (
	"testing"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/whale3d"
)

func BenchmarkParseWhaleGLB(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sc, err := whale3d.ParseGLB(assets.WhaleGLB)
		if err != nil {
			b.Fatal(err)
		}
		if len(sc.Meshes) == 0 {
			b.Fatal("empty scene")
		}
	}
}

func BenchmarkBuildSceneProps(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parts := whale3d.BuildSceneProps()
		if len(parts) == 0 {
			b.Fatal("empty props")
		}
	}
}
