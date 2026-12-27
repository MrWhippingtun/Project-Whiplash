-- Mouse, gamepad Back button and Menu Style. Loaded from external/mods.
ui = {}

--;=== saved menu style ===
local prefs = {accent = 'default', side = 'left', size = 'normal', dim = 'off', logo = 'show'}
do
	local f = io.open('save/ui.txt', 'r')
	if f then
		for l in f:lines() do
			local k, v = l:match('^(%w+)=(%w+)')
			if k and prefs[k] then prefs[k] = v end
		end
		f:close()
	end
end
local function savePrefs()
	local f = io.open('save/ui.txt', 'w')
	if not f then return end
	for k, v in pairs(prefs) do f:write(k .. '=' .. v .. '\n') end
	f:close()
end
local choices = {
	accent = {'default', 'red', 'orange', 'gold', 'green', 'blue', 'purple', 'pink', 'white'},
	side = {'left', 'right'}, size = {'small', 'normal', 'large'},
	dim = {'off', 'low', 'high'}, logo = {'show', 'hide'},
}
local colours = {red = {255, 72, 104}, orange = {255, 140, 40}, gold = {255, 205, 60}, green = {70, 220, 120},
	blue = {80, 160, 255}, purple = {170, 110, 255}, pink = {255, 110, 200}, white = {255, 255, 255}}
-- the highlighted menu text takes the accent colour
local lit = {}
for _, sec in ipairs({motif.title_info, motif.option_info}) do
	lit[sec.menu.item.active.TextSpriteData] = true
end
local realReset = textImgReset
function textImgReset(sprite, ...)
	realReset(sprite, ...)
	local c = lit[sprite] and colours[prefs.accent]
	if c then textImgSetColor(sprite, c[1], c[2], c[3]) end
end
local function label(v) return v:sub(1, 1):upper() .. v:sub(2) end
for key, list in pairs(choices) do
	local name = 'ui' .. key
	options.t_vardisplay[name] = function() return label(prefs[key]) end
	options.t_itemname[name] = function(t, item)
		local d = 0
		if getInput(-1, motif.option_info.menu.add.key, motif.option_info.menu.done.key) then d = 1
		elseif getInput(-1, motif.option_info.menu.subtract.key) then d = -1 end
		if d ~= 0 then
			sndPlay(motif.Snd, motif.option_info.cursor.move.snd[1], motif.option_info.cursor.move.snd[2])
			local at = 1
			for i, v in ipairs(list) do if v == prefs[key] then at = i end end
			prefs[key] = list[(at - 1 + d) % #list + 1]
			t.items[item].vardisplay = label(prefs[key])
			savePrefs()
		end
		return true
	end
end

local shade
local realBgDraw = bgDraw
function bgDraw(bg, layer, ...)
	realBgDraw(bg, layer, ...)
	if prefs.dim == 'off' or (layer or 0) ~= 0 then return end
	if not shade then
		shade = rectNew()
		rectSetLocalcoord(shade, 1280, 720)
		rectSetWindow(shade, 0, 0, 1280, 720)
		rectSetColor(shade, 0, 0, 0)
	end
	rectSetAlpha(shade, prefs.dim == 'low' and 90 or 160, prefs.dim == 'low' and 166 or 96)
	rectUpdate(shade)
	rectDraw(shade)
end

--;=== mouse and pad, read once a frame ===
local mx, my, lefts, rights = 0, 0, nil, 0
local moved, click, back, overRow = false, false, false, false
local padHeld, padEdge = false, false
local yHeld, yEdge = false, false
ui.pad = false -- whether a controller was used last

-- Controllers. The engine ties each player to the first, second... controller it
-- saw, so one plugged in later, or with another already there, can end up as
-- nobody's. The one that is used belongs to player 1 (see pad.go for online).
local slots, dirs = {}, {} -- per player: which controller (from 0), D-pad or stick
local moves = {DP = {'DP_U', 'DP_D', 'DP_L', 'DP_R'}, LS = {'LS_Y-', 'LS_Y+', 'LS_X-', 'LS_X+'}}
local function readSlots()
	for i = 1, 4 do slots[i], dirs[i] = gameOption('Joystick_P' .. i .. '.Joystick'), nil end
end
readSlots()
local realKeyDefault, realSetKeys = options.f_keyDefault, options.f_setKeyConfig
function options.f_keyDefault(...) realKeyDefault(...) readSlots() end
function options.f_setKeyConfig(...) realSetKeys(...) dirs = {} end
local seen, count, scans, frame = {}, 0, 0, 0
local notice, noticeFor = '', 0
local using, relay = slots[1] + 1, nil

-- in a fight: whoever plays alone may switch between keyboard and controllers
local function takeOver(input)
	local from
	for n = 1, 8 do
		if player(n) and aiLevel() == 0 then
			local r = getRemapInput(n)
			if from and from ~= r then return end -- two people on this computer
			from = r
		end
	end
	if not from or from == input then return end
	for n = 1, 8 do
		if player(n) and aiLevel() == 0 then remapInput(n, input) end
	end
end

local function pads(fight)
	local tok, idx = getJoystickKey()
	local key = getKey()
	if tok ~= '' then ui.pad = true elseif key ~= '' and not (relay and count > 0) then ui.pad = false end
	frame = frame + 1
	if frame % 20 == 1 then
		count = 0
		for i = 0, 7 do
			local on = getJoystickPresent(i)
			if on then count = count + 1 end
			if on ~= (seen[i] or false) and scans > 3 then
				notice, noticeFor = on and 'CONTROLLER CONNECTED' or 'CONTROLLER DISCONNECTED', 150
			end
			seen[i] = on
		end
		scans = scans + 1
		if using > 1 and not seen[using - 1] then
			using = 1
			online.send('pad at 1')
		end
	end
	local input
	if tok ~= '' then
		for i = 1, 4 do if slots[i] == idx - 1 then input = i end end
		if idx ~= using then
			using = idx
			online.send('pad at ' .. idx)
		end
		-- the stick moves you as well as the D-pad: whichever is used
		local kind = tok:match('^(%u%u)_')
		if input and moves[kind] then
			local now = dirs[input] or gameOption('Joystick_P' .. input .. '.up'):match('^(%u%u)_')
			if moves[now] and now ~= kind then setKeyConfig(input, idx - 1, moves[kind]) end
			if moves[now] then dirs[input] = kind end
		end
	elseif key ~= '' then
		for _, k in ipairs({'up', 'down', 'left', 'right', 'a', 'b', 'c', 'x', 'y', 'z', 'start', 'w', 'd'}) do
			if gameOption('Keys_P1.' .. k) == key then input = 1 end
		end
	end
	if fight and not online.fighting and input then takeOver(input) end
	-- does the launcher have to help?
	local help = relay or false
	if count == 0 then help = true
	elseif not (fight and online.fighting) then help = false
	elseif tok ~= '' then help = idx - 1 ~= slots[1] end
	if help ~= relay then
		relay = help
		online.send('pad relay ' .. (help and 'on' or 'off'))
	end
end
local function poll()
	moved, click, back, overRow = false, false, false, false
	pads(false)
	local joy = getJoystickKey()
	yHeld, yEdge = joy == 'Y', joy == 'Y' and not yHeld
	local held = joy == 'B'
	padHeld, padEdge = held, held and not padHeld
	local f = io.open('save/online/mouse.txt', 'r')
	if not f then return end
	local x, y, l, r = (f:read('*a') or ''):match('^(%d+) (%d+) (%d+) (%d+) end')
	f:close()
	if not x then return end
	x, y, l, r = tonumber(x), tonumber(y), tonumber(l), tonumber(r)
	if lefts then
		moved, click, back = x ~= mx or y ~= my, l > lefts, r > rights
	end
	if moved or click then ui.pad = false end
	mx, my, lefts, rights = x, y, l, r
end

-- Small boxes on top of everything: what the buttons do, and invites. Screens
-- set ui.hint every frame they want one.
local plate, ink
local function overlay(text, x, y, align, r, g, b, w)
	if not plate then
		plate = rectNew()
		rectSetLocalcoord(plate, 1280, 720)
		rectSetLayerno(plate, 2)
		ink = motif.title_info.textinput.TextSpriteData
	end
	rectSetColor(plate, r, g, b)
	rectSetAlpha(plate, 190, 66)
	rectSetWindow(plate, x, y, x + w, y + 34)
	rectUpdate(plate)
	rectDraw(plate)
	textImgReset(ink)
	textImgSetLayerno(ink, 2)
	textImgSetPos(ink, x + 14, y + 25)
	textImgSetScale(ink, 0.8, 0.8)
	textImgSetText(ink, text)
	textImgDraw(ink)
end
local hints = {
	type = {'Type it, then ENTER      BACKSPACE  Erase      INSERT  Paste      ESC  Cancel', 'Use the keyboard to type      B  Cancel'},
	wait = {'Waiting for the other player...      ESC  Change your pick', 'Waiting for the other player...      B  Change your pick'},
	save = {'ENTER  Save to my game      ESC  Back      W A S D  or  mouse  Move', 'A  Save to my game      B  Back      D-PAD  Move'},
	menu = {'ENTER  Select      ESC  Back      W S  or  mouse  Move      F5  Fill screen', 'A  Select      B  Back      D-PAD  Move'},
	pick = {'U I O J K L  Pick (each one is a colour)      ESC  Back      W A S D  or  mouse', 'A X Y  Pick (each one is a colour)      B  Back      D-PAD  Move'},
}
-- F5 fills the screen the window is on; F5 again goes back to a window. The
-- launcher remembers it for the next start (save/online/full.txt).
local full = gameOption('Video.Fullscreen')
do
	local f = io.open('save/online/full.txt', 'r')
	if f then
		full = f:read('*a') == 'on'
		f:close()
		toggleFullscreen(full)
	end
end
function ui.fill()
	full = not full
	toggleFullscreen(full)
	online.send('full ' .. (full and 'on' or 'off'))
end
local function screenKey()
	if not getKey('F5') then return end
	resetKey()
	ui.fill()
end
hook.add('loop', 'screenkey', screenKey)
local function showNotice(y)
	if noticeFor <= 0 then return end
	noticeFor = noticeFor - 1
	overlay(notice, 480, y, 1, 20, 90, 60, 330)
end
hook.add('loop', 'pads', function()
	pads(true)
	showNotice(130)
end)

local still = 999
local function pointer() -- the real one is hidden when the screen is filled
	still = moved and 0 or still + 1
	if not full or still > 180 or not plate then return end
	for i, s in ipairs({12, 8}) do
		local c = i == 1 and 0 or 255
		rectSetColor(plate, c, c, c)
		rectSetAlpha(plate, 255, 0)
		rectSetWindow(plate, mx - s / 2, my - s / 2, mx + s / 2, my + s / 2)
		rectUpdate(plate)
		rectDraw(plate)
	end
end
local realRefresh = refresh
function refresh(...)
	screenKey()
	local h = ui.hint and hints[ui.hint]
	if h then overlay(h[ui.pad and 2 or 1], 40, 686, 1, 10, 8, 20, ui.hint == 'wait' and 640 or 800) end
	if ui.toast then overlay(ui.toast, 700, 20, 1, 150, 30, 50, 560) end
	showNotice(20)
	ui.hint, ui.toast = nil, nil
	pointer()
	realRefresh(...)
	poll()
end
function ui.mouse() return mx, my, moved, click end
function ui.padY() return yEdge end
function ui.padB() return padEdge or back end -- B on a pad, or right click
-- For the text screens (rooms, mods, friends, account): the line under the
-- mouse when it moved or clicked, and whether it was a click. n = lines shown.
function ui.line(n)
	if not (moved or click) or mx < 70 or mx > 1000 then return nil, false end
	local step = 28 * math.min(1, 12 / math.max(1, n))
	local row = math.floor((my - 330 + step * 0.85) / step) + 1
	if row < 1 or row > n then return nil, false end
	local press = click
	moved, click = false, false -- used up, so it can't also press something on the next screen
	return row, press
end

-- which of the engine's key lists is being asked about
local function kind(keys)
	for _, n in ipairs({'title_info', 'option_info', 'replay_info'}) do
		local m = motif[n] and motif[n].menu
		if m then
			if m.done and keys == m.done.key then return 'done' end
			if m.cancel and keys == m.cancel.key then return 'cancel' end
		end
	end
	for _, p in ipairs({'p1', 'p2'}) do
		for _, n in ipairs({'teammenu', 'palmenu'}) do
			local m = motif.select_info[p][n]
			if m and m.done and keys == m.done.key then return 'pick' end
		end
	end
end
local realInput = getInput
function getInput(players, ...)
	local rest = {}
	for _, keys in ipairs({...}) do
		local k = kind(keys)
		if k == 'cancel' and (padEdge or back) then return true end
		if not netPlay() and click and k == 'pick' then return true end
		if not netPlay() and click and k == 'done' and overRow then
			moved, click = false, false -- one click, one press
			return true
		end
		-- the pad's B is also an attack button, which menus would take as "confirm"
		if not (k == 'done' and (padHeld or (yHeld and ui.toast))) then table.insert(rest, keys) end
	end
	if #rest == 0 then return false end
	return realInput(players, unpack(rest))
end

--;=== hovering over menu rows ===
local realCalc = main.f_menuCommonCalc
function main.f_menuCommonCalc(t, item, cursorPosY, moveTxt, sec, ...)
	ui.hint = 'menu'
	if sec == motif[main.group] and esc() then -- ESC never closes the game: only QUIT does
		for _, v in ipairs(t) do
			if v.itemname == 'exit' then esc(false) break end
		end
	end
	if online.menuTick and sec == motif[main.group] then online.menuTick() end
	local m = sec.menu or sec
	if (moved or click) and m.pos and m.boxcursor and m.item and m.item.spacing[2] > 0 then
		local c = m.boxcursor.coords
		local visible = #t
		if m.window and (m.window.visibleitems or 0) > 0 then visible = math.min(visible, m.window.visibleitems) end
		local row = math.floor((my - (m.pos[2] + c[2])) / m.item.spacing[2]) + 1
		local new = item - cursorPosY + row
		if row >= 1 and row <= visible and mx >= m.pos[1] + c[1] - 30 and mx <= m.pos[1] + math.max(c[3], 420)
			and t[new] and not t[new].itemname:match('^spacer%d*$') then
			if new ~= item then sndPlay(motif.Snd, sec.cursor and sec.cursor.move.snd[1] or 100, sec.cursor and sec.cursor.move.snd[2] or 0) end
			item, cursorPosY, overRow = new, row, true
		end
	end
	return realCalc(t, item, cursorPosY, moveTxt, sec, ...)
end

--;=== character select (never online: both games must see the same inputs) ===
local realSelect = start.f_selectMenu
function start.f_selectMenu(side, cmd, player, member, selectState)
	ui.hint = 'pick'
	if side ~= 1 or selectState ~= 0 or not (moved or click) or netPlay() or not start.c[player] then
		return realSelect(side, cmd, player, member, selectState)
	end
	local s, over = motif.select_info, false
	for y = 0, s.rows - 1 do
		for x = 0, s.columns - 1 do
			local c = start.t_grid[y + 1] and start.t_grid[y + 1][x + 1]
			if c and c.char ~= nil and c.hidden ~= 2 and c.skip ~= 1 then
				local px, py = s.pos[1] + c.x, s.pos[2] + c.y
				if mx >= px and mx < px + s.cell.size[1] and my >= py and my < py + s.cell.size[2] then
					start.c[player].selX, start.c[player].selY, over = x, y, true
				end
			end
		end
	end
	if not (over and click) then return realSelect(side, cmd, player, member, selectState) end
	local realPal = main.f_btnPalNo
	main.f_btnPalNo = function() return 1 end
	local a, b = realSelect(side, cmd, player, member, selectState)
	main.f_btnPalNo = realPal
	return a, b
end

-- a mouse click has no controller number, which the menus need: count it as player 1
local realLast = getLastInputController
function getLastInputController()
	local n = realLast()
	if n < 1 then return 1 end
	return n
end

-- Leaving the settings in any way keeps them, except RETURN WITHOUT SAVING.
local dropped = false
local realReturn = options.t_itemname['return']
options.t_itemname['return'] = function(...)
	local r = realReturn(...)
	if main.close then dropped = true end
	return r
end
local realOptions = main.t_itemname.options
main.t_itemname.options = function(...)
	local loop = realOptions(...)
	return function(...)
		dropped = false
		local r = loop(...)
		if options.modified and not dropped then options.f_saveCfg(false) end
		options.modified = false
		return r
	end
end

-- The engine forgets keys changed in the pause menu. Save them, and tell the
-- launcher, which puts them into every copy of the game.
local realPause = menu.f_run
function menu.f_run()
	local cfg = menu.itemname == 'keyboard' or menu.itemname == 'gamepad'
	local active = realPause()
	if cfg and menu.itemname == '' and options.modified then
		-- online, other settings are borrowed from the match: only the keys are kept
		if not online.fighting then options.f_saveCfg(false) end
		options.modified = false
		for _, k in ipairs({'up', 'down', 'left', 'right', 'a', 'b', 'c', 'x', 'y', 'z', 'start', 'w', 'd'}) do
			online.send('key ' .. k .. ' ' .. gameOption('Keys_P1.' .. k))
		end
	end
	return active
end
