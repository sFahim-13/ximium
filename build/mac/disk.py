# How the disk image looks, for dmgbuild. build/mac.sh runs it.
app = defines["app"]  # noqa: F821
files = [app]
symlinks = {"Applications": "/Applications"}
icon = "build/mac/ximium.icns"
background = "build/mac/back.png"  # with back@2x.png for sharp screens
format = "ULFO"
window_rect = ((200, 160), (640, 448))  # the title bar is part of the height
icon_locations = {"Ximium.app": (160, 178), "Applications": (480, 178)}
icon_size = 112
text_size = 13
