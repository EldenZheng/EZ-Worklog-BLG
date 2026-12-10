//go:build !((!gles && !arm && !arm64 && !android && !ios && !mobile && !test_web_driver && !wasm) || (darwin && !mobile && !ios && !wasm && !test_web_driver))

package gl

// worklogMipmaps is off where OpenGL ES is used, which has no such switch.
const worklogMipmaps = false
