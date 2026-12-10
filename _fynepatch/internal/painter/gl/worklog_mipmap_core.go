//go:build (!gles && !arm && !arm64 && !android && !ios && !mobile && !test_web_driver && !wasm) || (darwin && !mobile && !ios && !wasm && !test_web_driver)

package gl

// worklogMipmaps says the graphics card makes the smaller copies of a moving
// picture: desktop OpenGL 2.1 does, as gl_core.go is built for.
const worklogMipmaps = true
