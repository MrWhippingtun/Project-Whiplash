-- Small text chat in the corner during online matches. T types, ENTER sends.
local open, text, lines, id, shown, tick, back = false, '', {}, nil, 0, 0, 0
local order = {'up', 'down', 'left', 'right', 'a', 'b', 'c', 'x', 'y', 'z', 'start', 'd', 'w', 'menu'}

-- While you type, your letters must not move your fighter.
local function keys(on)
	for p = 1, 2 do
		local m = {}
		for i, k in ipairs(order) do
			m[i] = on and gameOption('Keys_P' .. p .. '.' .. k) or 'Not used'
		end
		setKeyConfig(p, -1, m)
	end
end

-- The other player can't be frozen, so online the fight goes on behind this
-- menu, with your controls let go. ESC opens it (the launcher sends F9).
local paused, row, told = false, 1, false
local items = {'RESUME', 'CHANGE CONTROLS', 'FILL SCREEN / WINDOW  (F5)', 'LEAVE MATCH'}
local controls, waiting = false, false
local moves = {{'up', 'JUMP'}, {'down', 'CROUCH'}, {'left', 'LEFT'}, {'right', 'RIGHT'}, {'x', 'LIGHT PUNCH'}, {'y', 'MEDIUM PUNCH'},
	{'z', 'HEAVY PUNCH'}, {'a', 'LIGHT KICK'}, {'b', 'MEDIUM KICK'}, {'c', 'HEAVY KICK'}, {'w', 'CALL TEAMMATE'}, {'d', 'OVERDRIVE'}, {'start', 'START'}}
-- gives a button a new key; a key already in use swaps places
local function bind(i, key)
	local old = gameOption('Keys_P1.' .. moves[i][1])
	for n, m in ipairs(moves) do
		if n ~= i and gameOption('Keys_P1.' .. m[1]) == key then
			modifyGameOption('Keys_P1.' .. m[1], old)
			online.send('key ' .. m[1] .. ' ' .. old)
		end
	end
	modifyGameOption('Keys_P1.' .. moves[i][1], key)
	online.send('key ' .. moves[i][1] .. ' ' .. key)
end
local dark = rectNew()
rectSetLocalcoord(dark, 1280, 720)
rectSetLayerno(dark, 2)
rectSetColor(dark, 0, 0, 0)
rectSetAlpha(dark, 170, 86)

function online.chatReset()
	if open or paused or back > 0 then keys(true) end
	if told then online.send('fight off') end
	paused, told, controls, waiting = false, false, false, false
	open, text, lines, shown, back = false, '', {}, 0, 0
end

local function put(s, y, r, g, b, x)
	local t = motif.title_info.textinput.TextSpriteData
	textImgReset(t)
	textImgSetLayerno(t, 2)
	-- old 4:3 stages are drawn in the middle, so start inside their picture
	local wide = gameWidth() / gameHeight() > 1.5
	textImgSetPos(t, x or (wide and 22 or 186), y)
	textImgSetScale(t, 0.85, 0.85)
	textImgSetColor(t, r, g, b)
	textImgSetText(t, s)
	textImgDraw(t)
	textImgSetColor(t, 255, 255, 255)
end

hook.add('loop', 'chat', function()
	if not online.fighting then return end
	tick = tick + 1
	online.ticks = (online.ticks or 0) + 1
	if not told then
		told = true
		online.send('fight on')
	end
	if tick % 30 == 0 then
		local f = io.open('save/online/chat.txt', 'r')
		if f ~= nil then
			local s = f:read('*a')
			f:close()
			local n = s:match('^id=(%d+)\n')
			if n ~= nil and n ~= id and s:match('\nend\n$') then
				if id ~= nil or tick > 30 then shown = 420 end
				id, lines = n, {}
				for l in s:gmatch('[^\n]+') do
					if not l:match('^id=%d+$') and l ~= 'end' then table.insert(lines, l) end
				end
			end
		end
	end
	if back > 0 then
		back = back - 1
		if back == 0 then keys(true) end
	end
	if paused then
		local done = getKey('F9')
		rectSetWindow(dark, 400, controls and 120 or 220, 880, controls and 672 or 520)
		rectUpdate(dark)
		rectDraw(dark)
		if controls then
			local key = getKey()
			if waiting then
				if done then waiting = false
				elseif key ~= '' and key ~= 'ESCAPE' and key ~= 'F5' and key ~= 't' then
					bind(row, key)
					waiting = false
				end
			elseif done then
				controls, row = false, 2
			elseif key == 'UP' or key == 'w' then row = (row - 2) % #moves + 1
			elseif key == 'DOWN' or key == 's' then row = row % #moves + 1
			elseif key == 'RETURN' or key == 'KP_ENTER' then waiting = true end
			resetKey()
			put('CONTROLS  (keyboard)', 162, 255, 210, 120, 440)
			for i, v in ipairs(moves) do
				if not controls then break end
				local c = i == row and 255 or 170
				put((i == row and '>  ' or '    ') .. v[2], 164 + i * 36, c, c, c, 440)
				put(waiting and i == row and 'press a key...' or gameOption('Keys_P1.' .. v[1]):upper(), 164 + i * 36, c, c, c, 700)
			end
			put('ENTER  Change      ESC  Back', 658, 170, 170, 185, 440)
			return
		end
		if getKey('UP') or getKey('w') then row = (row - 2) % #items + 1
		elseif getKey('DOWN') or getKey('s') then row = row % #items + 1
		elseif getKey('RETURN') or getKey('KP_ENTER') or getKey('j') then
			if row == 1 then done = true
			elseif row == 2 then controls, row = true, 1
			elseif row == 3 then ui.fill()
			else
				paused, back = false, 15
				resetKey()
				online.quit = true
				endMatch()
				return
			end
		end
		resetKey()
		put('PAUSED  (the fight keeps going)', 262, 255, 210, 120, 440)
		for i, v in ipairs(items) do
			local c = i == row and 255 or 170
			put((i == row and '>  ' or '    ') .. v, 270 + i * 44, c, c, c, 440)
		end
		put('W S  Move      ENTER  Choose', 504, 170, 170, 185, 440)
		if done then paused, back = false, 15 end
		return
	end
	if open then
		if getKey('RETURN') or getKey('ESCAPE') or getKey('F9') then
			if getKey('RETURN') and text:match('%S') then online.send('chat ' .. text) end
			open, text, back = false, '', 15
			esc(false)
		elseif getKey('BACKSPACE') then
			text = text:sub(1, -2)
		elseif #text < 80 then
			text = text .. (getKeyText() or ''):gsub('[%c\\]', '')
		end
		resetKey()
		put('> ' .. text .. (tick % 30 < 15 and '_' or ''), 690, 255, 210, 120)
	elseif getKey('F9') then
		paused, row, back = true, 1, 0
		keys(false)
		resetKey()
	elseif back == 0 and getKey('t') then
		open, text = true, ''
		keys(false)
		resetKey()
	elseif tick < 360 and #lines == 0 then
		put('T = chat     ESC = pause menu', 690, 200, 200, 210)
	end
	if shown > 0 or open then
		shown = math.max(0, shown - 1)
		for i, l in ipairs(lines) do put(l, 690 - (#lines - i + 1) * 28, 255, 255, 255) end
	end
end)

function online.chatStart() tick = 0 end
