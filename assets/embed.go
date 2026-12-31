package assets

import _ "embed"

// AppIconPNG is the 1024x1024 C-Tide whale app icon embedded for high-res branding.
//
//go:embed icons/AppIcon.png
var AppIconPNG []byte

// AppIconUI is the 128x128 (@2x..@4x crisp) C-Tide whale icon for 14-28pt in-app UI badges,
// cutting decode latency and decoded bitmap memory by ~64x vs the 1024x1024 master asset.
//
//go:embed icons/AppIconUI.png
var AppIconUI []byte

// TrayTemplatePNG is the 36x36 (@2x) monochrome whale template icon for the macOS menu bar.
//
//go:embed icons/TuckTemplate@2x.png
var TrayTemplatePNG []byte

// The paired tray icons are both 18 pt templates at 2x, so turning the
// whale never changes the position of adjacent status items.
//
//go:embed icons/WhalePeek@2x.png
var WhalePeekPNG []byte

//go:embed icons/WhaleSwim@2x.png
var WhaleSwimPNG []byte

// WhaleGLB is the original multi-part 3D Tuck whale & dual side-keycap glTF 2.0 binary.
//
//go:embed models/Tuck-Whale.glb
var WhaleGLB []byte
