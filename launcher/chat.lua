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

function online.chatReset()
	if open or back > 0 then keys(true) end
	open, text, lines, shown, back = false, '', {}, 0, 0
end

local function put(s, y, r, g, b)
	local t = motif.title_info.textinput.TextSpriteData
	textImgReset(t)
	textImgSetLayerno(t, 2)
	-- old 4:3 stages are drawn in the middle, so start inside their picture
	local wide = gameWidth() / gameHeight() > 1.5
	textImgSetPos(t, wide and 22 or 186, y)
	textImgSetScale(t, 0.85, 0.85)
	textImgSetColor(t, r, g, b)
	textImgSetText(t, s)
	textImgDraw(t)
	textImgSetColor(t, 255, 255, 255)
end

hook.add('loop', 'chat', function()
	if not online.fighting then return end
	tick = tick + 1
	if tick % 12 == 0 then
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
	if open then
		if getKey('RETURN') or getKey('ESCAPE') then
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
	elseif back == 0 and getKey('t') then
		open, text = true, ''
		keys(false)
		resetKey()
	elseif tick < 360 and #lines == 0 then
		put('T = chat', 690, 200, 200, 210)
	end
	if shown > 0 or open then
		shown = math.max(0, shown - 1)
		for i, l in ipairs(lines) do put(l, 690 - (#lines - i + 1) * 28, 255, 255, 255) end
	end
end)

function online.chatStart() tick = 0 end
