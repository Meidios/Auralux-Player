package main

// FrameNote surface roles are shared by GDI, Direct2D and owner-drawn menus.
// Signal colors remain independent of the controls and window chrome.
var (
	cAction, cOnAction, cActiveInk                           uint32
	cDisabledFill, cDisabledEdge, cCheckGlyph                uint32
	cCheckFill, cCheckEdge, cCheckHoverEdge, cCheckPressEdge uint32
	cCheckHoverFill, cCheckPressFill                         uint32
	cVURedOn, cVUYellowOn                                    uint32
	cActionHover, cActionPressed                             uint32
	cBG, cHeader, cPanel, cCard, cSurfaceDeep                uint32
	cHover, cPressed, cEdge, cBorder, cScroll                uint32
	cText, cMuted, cFaint, cDisabled, cLink                  uint32
	cSelection                                               uint32
	cGrid, cGridStrong                                       uint32

	cReady             uint32
	cSpecFill          uint32
	cSpecLine          uint32
	cSpecTrace         uint32
	cWarn              uint32
	cDanger            uint32
	cWaveInactive      uint32
	cClipGuide         uint32
	cVUGreenOn         uint32
	cVUGreenOff        uint32
	cVUYellowOff       uint32
	cVURedOff          uint32
	cVUHighlight       uint32
	cCorrelationNeg    uint32
	cCorrelationPos    uint32
	cTargetZone        uint32
	cHistoryOutline    uint32
	cStereoTrail       uint32
	cStereoLine        uint32
	cStereoCore        uint32
	cStereoPeak        uint32
	cStereoGoldPalette = [4]uint32{rgb(150, 51, 16), rgb(238, 92, 14), rgb(255, 160, 18), rgb(255, 228, 79)}
)

// Light lists use an opaque selection. Dark selections blend into each surface.
func selectionOn(surface uint32) uint32 {
	if cSelection != 0 {
		return cSelection
	}
	return lerpColor(surface, cAction, 46.0/255)
}

// SVG fallbacks for both themes are cached before the window is painted.
func themeInk(day bool) (text, muted uint32) {
	if day {
		return rgb(36, 37, 38), rgb(73, 73, 71)
	}
	return rgb(236, 238, 241), rgb(165, 170, 178)
}

func setTheme(mode int) {
	cText, cMuted = themeInk(mode == 1)
	if mode == 1 {
		cBG = rgb(205, 202, 197)
		cHeader = rgb(218, 215, 210)
		cPanel = rgb(230, 227, 222)
		cCard = rgb(244, 242, 238)
		cSurfaceDeep = rgb(209, 206, 201)
		cHover = rgb(226, 223, 218)
		cPressed = rgb(200, 196, 190)
		cEdge = rgb(173, 169, 163)
		cBorder = rgb(109, 107, 104)
		cFaint = rgb(79, 79, 77)
		cDisabled = rgb(117, 115, 111)
		cDisabledFill, cDisabledEdge = rgb(206, 203, 198), rgb(183, 180, 175)
		cScroll = lerpColor(cSurfaceDeep, cMuted, 77.0/255)
		cAction, cOnAction = rgb(28, 96, 150), rgb(255, 255, 255)
		cActionHover = rgb(23, 78, 127)
		cActionPressed = rgb(16, 61, 100)
		cSelection = rgb(175, 209, 236)
		cLink = rgb(16, 77, 121)
		cActiveInk = cOnAction
		cCheckFill, cCheckEdge, cCheckGlyph = cCard, cBorder, cOnAction
		cCheckHoverEdge, cCheckPressEdge = rgb(79, 79, 79), rgb(141, 141, 141)
		cCheckHoverFill, cCheckPressFill = cActionHover, cActionPressed
		cGrid = lerpColor(cSurfaceDeep, cEdge, .48)
		cGridStrong = cEdge
		cSpecFill = lerpColor(cSurfaceDeep, cAction, .24)
		cSpecLine = cLink
		cSpecTrace = cMuted
		cWaveInactive = cFaint
		cClipGuide = cEdge
		cTargetZone = lerpColor(cSurfaceDeep, cAction, .14)
		cReady = rgb(16, 96, 65)
		cWarn = rgb(118, 79, 0)
		cVUYellowOn = rgb(138, 91, 0)
		cDanger = rgb(164, 41, 51)
		cVUGreenOn, cVURedOn = rgb(33, 116, 80), rgb(180, 53, 53)
		cVUGreenOff = rgb(201, 198, 192)
		cVUYellowOff, cVURedOff = cVUGreenOff, cVUGreenOff
		cVUHighlight = cCard
		cCorrelationNeg = rgb(180, 56, 71)
		cCorrelationPos = rgb(22, 115, 76)
		cHistoryOutline = cCard
		cStereoGoldPalette = [4]uint32{rgb(166, 83, 47), rgb(189, 71, 9), rgb(174, 81, 0), rgb(125, 53, 0)}
		cStereoTrail = rgb(145, 190, 207)
		cStereoLine = rgb(61, 145, 177)
		cStereoCore = rgb(24, 119, 163)
		cStereoPeak = rgb(10, 90, 135)
		return
	}
	cBG = rgb(20, 20, 22)
	cHeader = rgb(27, 27, 29)
	cPanel = rgb(32, 32, 34)
	cCard = rgb(37, 38, 40)
	cSurfaceDeep = rgb(24, 24, 26)
	cHover = rgb(42, 43, 46)
	cPressed = cSurfaceDeep
	cEdge = rgb(52, 55, 60)
	cBorder = rgb(68, 72, 78)
	cFaint = rgb(148, 151, 156)
	cDisabled = rgb(110, 116, 124)
	cScroll = rgb(78, 82, 88)
	cActionHover = rgb(180, 226, 253)
	cActionPressed = rgb(148, 194, 223)
	cAction, cOnAction = rgb(168, 221, 253), rgb(0, 0, 0)
	cDisabledFill, cDisabledEdge = cBG, cEdge
	cSelection, cActiveInk = 0, cAction
	cCheckFill, cCheckEdge, cCheckGlyph = rgb(59, 59, 59), rgb(133, 133, 133), rgb(59, 59, 59)
	cCheckHoverEdge, cCheckPressEdge = rgb(172, 172, 172), rgb(110, 110, 110)
	cCheckHoverFill, cCheckPressFill = rgb(223, 242, 254), rgb(113, 200, 252)
	cLink = cAction
	cGrid = lerpColor(cSurfaceDeep, cEdge, .70)
	cGridStrong = cBorder
	cSpecFill = lerpColor(cSurfaceDeep, cAction, .21)
	cSpecLine = cAction
	cSpecTrace = cMuted
	cWaveInactive = cFaint
	cClipGuide = cBorder
	cTargetZone = lerpColor(cSurfaceDeep, cAction, .09)
	cReady = rgb(96, 224, 177)
	cWarn = rgb(255, 198, 119)
	cDanger = rgb(255, 131, 144)
	cVURedOn, cVUYellowOn = cDanger, cWarn
	cVUGreenOn = rgb(58, 214, 161)
	cVUGreenOff = rgb(32, 55, 50)
	cVUYellowOff = rgb(57, 53, 38)
	cVURedOff = rgb(66, 41, 49)
	cVUHighlight = rgb(224, 239, 230)
	cCorrelationNeg = rgb(249, 119, 137)
	cCorrelationPos = rgb(84, 214, 171)
	cHistoryOutline = rgb(10, 10, 12)
	cStereoGoldPalette = [4]uint32{rgb(150, 51, 16), rgb(238, 92, 14), rgb(255, 160, 18), rgb(255, 228, 79)}
	cStereoTrail = rgb(38, 88, 105)
	cStereoLine = rgb(60, 153, 181)
	cStereoCore = rgb(116, 218, 238)
	cStereoPeak = rgb(236, 253, 255)
}

func init() { setTheme(0) }

// Installed Windows faces. Native text rendering supplies glyph fallback for
// filenames in other scripts. Fixed-pitch timecodes never shift while playing.
const workspaceFace = "Segoe UI"
const readoutFace = "Consolas"

func (a *App) initWorkspaceFonts() {
	a.fontTitle = createFontFace(workspaceFace, 20, FW_SEMIBOLD)
	a.fontSection = createFontFace(workspaceFace, 15, FW_SEMIBOLD)
	a.fontBody = createFontFace(workspaceFace, 14, FW_NORMAL)
	a.fontSmall = createFontFace(workspaceFace, 13, FW_NORMAL)
	a.fontMetric = createFontFace(readoutFace, 20, FW_SEMIBOLD)
	a.fontNumber = createFontFace(readoutFace, 14, FW_NORMAL)
	a.fontTiny = createFontFace(workspaceFace, 12, FW_NORMAL)
}
