package assets

import _ "embed"

// AppIconPNG is the 1024x1024 C-Tide whale app icon embedded for in-app branding.
//
//go:embed icons/AppIcon.png
var AppIconPNG []byte

// TrayTemplatePNG is the 36x36 (@2x) monochrome whale template icon for the macOS menu bar.
//
//go:embed icons/TuckTemplate@2x.png
var TrayTemplatePNG []byte

// WhaleGLB is the original multi-part 3D Tuck whale & dual side-keycap glTF 2.0 binary.
//
//go:embed models/Tuck-Whale.glb
var WhaleGLB []byte
