//go:build !((!gles && !arm && !arm64 && !android && !ios && !mobile && !test_web_driver && !wasm) || (darwin && !mobile && !ios && !wasm && !test_web_driver))

package gl

// WorklogSeesThrough is off where OpenGL ES is used: no window is made see-through there.
const WorklogSeesThrough = false

func worklogBlendApart(_, _, _, _ uint32) {}
