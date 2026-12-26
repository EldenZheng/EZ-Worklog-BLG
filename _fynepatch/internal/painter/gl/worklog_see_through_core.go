//go:build (!gles && !arm && !arm64 && !android && !ios && !mobile && !test_web_driver && !wasm) || (darwin && !mobile && !ios && !wasm && !test_web_driver)

package gl

import "github.com/go-gl/gl/v2.1/gl"

// WorklogSeesThrough says a window drawn by this OpenGL can be seen through:
// it can blend alpha apart from colour.
const WorklogSeesThrough = true

func worklogBlendApart(src, dest, alphaSrc, alphaDest uint32) {
	gl.BlendFuncSeparate(src, dest, alphaSrc, alphaDest)
}
