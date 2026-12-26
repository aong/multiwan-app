package ui

import _ "embed"

//go:embed index.html
var IndexHTML []byte

//go:embed favicon.ico
var FaviconICO []byte

//go:embed tray32.png
var TrayIconPNG []byte
