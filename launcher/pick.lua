-- The pick screen, the loading screen and names over the life bars.
local sprites = {} -- portraits by id: {small, big}
local box = rectNew()
rectSetLocalcoord(box, 1280, 720)

local function plate(x, y, w, h, r, g, b, a)
	rectSetColor(box, r, g, b)
	rectSetAlpha(box, a or 255, 256 - (a or 255))
	rectSetWindow(box, x, y, x + w, y + h)
	rectUpdate(box)
	rectDraw(box)
end

local function frame(x, y, w, h, t, r, g, b)
	plate(x, y, w, t, r, g, b)
	plate(x, y + h - t, w, t, r, g, b)
	plate(x, y, t, h, r, g, b)
	plate(x + w - t, y, t, h, r, g, b)
end

-- side: 1 = starts at x, 0 = centred on x, -1 = ends at x
local function say(s, x, y, k, side, r, g, b, layer)
	local t = motif.title_info.textinput.TextSpriteData
	textImgReset(t)
	textImgSetLayerno(t, layer or 0)
	textImgSetAlign(t, side or 1)
	textImgSetPos(t, x, y)
	textImgSetScale(t, k, k)
	textImgSetColor(t, r or 255, g or 255, b or 255)
	textImgSetText(t, s)
	textImgDraw(t)
	textImgSetColor(t, 255, 255, 255)
	textImgSetAlign(t, 1)
end

local function sprite(f)
	if f == nil or f.icon == '' then return {} end
	if sprites[f.id] == nil then
		sprites[f.id] = {}
		local fine, sff = pcall(sffNew, f.icon)
		if fine and sff then
			for i = 1, 2 do
				local a = animNew(sff, '9000,' .. (i - 1) .. ', 0,0, -1')
				local info = a and animGetSpriteInfo(a, 9000, i - 1)
				if info and info.Size[1] > 0 and info.Size[2] > 0 then
					animSetLocalcoord(a, 1280, 720)
					sprites[f.id][i] = {a = a, w = info.Size[1], h = info.Size[2], ox = info.Offset[1], oy = info.Offset[2]}
				end
			end
		end
	end
	return sprites[f.id]
end

-- draws a portrait inside a box, as big as fits
local function portrait(s, x, y, w, h)
	if s == nil then return end
	local k = math.min(w / s.w, h / s.h)
	local px, py = x + (w - s.w * k) / 2, y + h - s.h * k
	animReset(s.a, {'pos', 'scale'})
	animSetScale(s.a, k, k)
	animSetPos(s.a, px + s.ox * k, py + s.oy * k)
	animUpdate(s.a)
	animDraw(s.a)
end

local function roster()
	local l, by = {}, {}
	local f = io.open('save/online/roster.txt', 'r')
	if f == nil then return l, by end
	for line in (f:read('*a') or ''):gmatch('[^\r\n]+') do
		local id, who, icon, name = line:match('^(%x+)|(%a+)|([^|]*)|(.*)$')
		if id then
			local c = {id = id, who = who, icon = icon, name = name}
			table.insert(l, c)
			by[id] = c
		end
	end
	f:close()
	return l, by
end

local function back()
	local bg = motif.selectbgdef
	clearColor(bg.bgclearcolor[1], bg.bgclearcolor[2], bg.bgclearcolor[3])
	bgDraw(bg.BGDef, 0)
	bgDraw(bg.BGDef, 1)
	plate(0, 0, 1280, 720, 8, 6, 20, 150)
end

local function snd(name)
	local s = motif[main.group].cursor[name].snd
	if s.default then s = s.default end
	if s[1] then sndPlay(motif.Snd, s[1], s[2]) end
end

local orange, blue = {240, 120, 40}, {70, 170, 240}

local function stages()
	local l = {{name = 'Random'}}
	for _, i in ipairs(main.t_selectableStages) do
		local s = main.t_selStages[i]
		-- only the starter stages are on both computers
		local file = s and s.def and s.def:lower():gsub('\\', '/'):match('^stages/(.*)$')
		if file and online.starterStage[file] then
			table.insert(l, {name = s.name or file, path = s.def})
		end
	end
	return l
end

local at, stageAt = 1, 1 -- remembered between fights

-- Both the pick screen and the look at a friend's characters. Runs until the
-- launcher moves on; returns the newest state.
function online.pickScreen(s)
	local view = s.mode == 'view'
	local list, by = roster()
	local maps, tick, t0, last, scroll = stages(), 0, os.time(), {}, 0
	if at > #list or view then at = 1 end
	local COLS, SIZE, GAP = 18, 56, 6
	local X = 640 - (COLS * (SIZE + GAP) - GAP) / 2
	local ROWS = 3
	local Y = 672 - ROWS * (SIZE + GAP)
	local first, firstPal = nil, 1 -- 2v2 against players: the first of your two
	resetKey()
	while true do
		tick = tick + 1
		if tick % 6 == 0 then
			local n = online.state()
			if n.mode ~= s.mode then return n end
			if n.id ~= s.id then
				if view then list, by = roster() end
				if n.theirs ~= s.theirs and n.theirs ~= '' then snd('done') end
			end
			s = n
		end
		local picked = not view and s.mine ~= nil and s.mine ~= ''
		-- moving around, by keys, pad or mouse
		local keys, old = motif.select_info.cell, at
		if not picked and #list > 0 then
			if getInput(-1, keys.right.key) then at = at % #list + 1
			elseif getInput(-1, keys.left.key) then at = (at - 2) % #list + 1
			elseif getInput(-1, keys.down.key) then at = at + COLS <= #list and at + COLS or (at - 1) % COLS + 1
			elseif getInput(-1, keys.up.key) then
				if at > COLS then at = at - COLS else
					while at + COLS <= #list do at = at + COLS end
				end
			end
		end
		local mx, my, moved, click = ui.mouse()
		local over = nil
		if mx >= X and my >= Y and my < Y + ROWS * (SIZE + GAP) then
			local c, r = math.floor((mx - X) / (SIZE + GAP)), math.floor((my - Y) / (SIZE + GAP))
			if c < COLS then over = (r + scroll) * COLS + c + 1 end
			if over and over > #list then over = nil end
		end
		if over and (moved or click) and not picked then at = over end
		if at ~= old then snd('move') end
		local row = math.floor((at - 1) / COLS)
		scroll = math.max(math.min(scroll, row), row - ROWS + 1)

		-- choosing
		local pal = 0
		if not ui.padB() and not ui.padY() and getInput(-1, motif.select_info.done.key) then
			pal = main.f_btnPalNo(math.max(1, getLastInputController()))
			if pal == 0 then pal = 1 end
		elseif click and over and not picked then
			pal = 1
		end
		local late = not view and not picked and tonumber(s.limit or 0) > 0 and os.time() - t0 >= tonumber(s.limit)
		if (pal > 0 or late) and not picked and list[at] and tick > 20 then
			if view then
				online.send('pick ' .. list[at].id .. ' 1')
			else
				local two = tonumber(s.need or 1) == 2
				if two and first == nil and not late then
					first, firstPal = list[at], math.max(1, pal)
				else
					local st = maps[stageAt]
					if st.path == nil and #maps > 1 then st = maps[math.random(2, #maps)] end
					local a = first or list[at]
					online.send('pick ' .. a.id .. ' ' .. (first and firstPal or math.max(1, pal)) .. ' ' .. (two and list[at].id or '-') .. ' ' .. math.max(1, pal) .. ' ' .. (st.path or ''))
					s.mine, s.mine2 = a.id, two and list[at].id or ''
				end
			end
			snd('done')
		end
		if not view and s.me == '1' and not picked and (getKey('TAB') or ui.padY()) then
			stageAt = stageAt % #maps + 1
			snd('move')
			resetKey()
		end
		if esc() or ui.padB() then
			esc(false)
			resetKey()
			if picked then
				online.send('unpick')
				s.mine, first = '', nil
			elseif first then
				first = nil
			else
				online.send('leave')
				return nil
			end
		end

		back()
		local hover = list[at]
		local mine = view and hover or by[s.mine or ''] or first or hover
		local mine2 = picked and by[s.mine2 or ''] or first and not picked and hover or nil
		local theirs = by[s.theirs or '']
		local left, right = mine, theirs
		local left2, right2 = mine2, by[s.theirs2 or '']
		if s.me == '2' then left, right, left2, right2 = theirs, mine, right2, left2 end
		say(view and ((s.vs or '') .. "'s characters") or (s.title or 'CHOOSE YOUR FIGHTER'), 640, 52, 1.25, 0)
		if (s.news or '') ~= '' then say(s.news, 640, 86, 0.9, 0, 255, 215, 120) end
		for side = 1, 2 do
			local c, c2 = right, right2
			if side == 1 then c, c2 = left, left2 end
			local col = side == 1 and orange or blue
			local isMe = view or (s.me == '1') == (side == 1)
			local x = side == 1 and 60 or 840
			if not (view and side == 2) then
				plate(x, 100, 380, Y - 130, 14, 12, 30, 170)
				frame(x, 100, 380, Y - 130, 3, col[1], col[2], col[3])
				if c then
					local spr = sprite(c)
					local w = c2 and 170 or 340
					portrait(spr[2] or spr[1], x + 20, 112, w, Y - 220)
					if c2 then
						local spr2 = sprite(c2)
						portrait(spr2[2] or spr2[1], x + 190, 112, w, Y - 220)
					end
				end
				local name = c and c.name or 'Choosing...'
				if c2 then name = name .. '  +  ' .. c2.name end
				say(name, x + 190, Y - 70, c2 and 0.8 or 1.15, 0)
				if not view then
					local who = isMe and (s.myname or 'You') or (s.vs or '?')
					local ready = isMe and picked or (not isMe and theirs ~= nil)
					say(who .. (ready and '  -  READY' or ''), x + 190, Y - 42, 0.85, 0, col[1] + 15, col[2] + 40, math.min(255, col[3] + 60))
				end
			end
		end
		if not view then
			if (s.pre or '') ~= '' then say(s.pre, 640, 430, 0.75, 0, 140, 220, 255) end
			local bots = online.coop(s)
			say(bots and '+' or 'VS', 640, 270, 2.2, 0)
			if bots then say((s.kind or ''):match('^boss') and 'against a random boss' or 'against two bots', 640, 300, 0.75, 0, 170, 170, 200)
			elseif s.kind == 'team' then say('2V2', 640, 300, 0.9, 0, 255, 215, 120)
			elseif s.need == '2' and not picked then say(first and 'Pick your second fighter' or 'Pick your first fighter', 640, 300, 0.75, 0, 255, 215, 120) end
			if s.me == '1' then
				say('STAGE', 640, 330, 0.8, 0, 170, 170, 200)
				say(maps[stageAt].name, 640, 358, 0.9, 0)
				say((ui.pad and 'Y' or 'TAB') .. ' = change', 640, 384, 0.7, 0, 170, 170, 200)
			else
				say('Player 1 picks the stage', 640, 340, 0.75, 0, 170, 170, 200)
			end
			local lim = tonumber(s.limit or 0)
			if lim > 0 and not picked then say(tostring(math.max(0, lim - (os.time() - t0))), 640, 150, 1.6, 0) end
		elseif (s.pct or '') ~= '' then
			plate(500, 330, 500, 22, 30, 28, 50, 220)
			plate(500, 330, 5 * math.min(100, tonumber(s.pct) or 0), 22, orange[1], orange[2], orange[3])
		end
		for r = 0, ROWS - 1 do
			for c = 0, COLS - 1 do
				local i = (r + scroll) * COLS + c + 1
				local x, y, f = X + c * (SIZE + GAP), Y + r * (SIZE + GAP), list[i]
				plate(x, y, SIZE, SIZE, 24, 20, 44, f and 230 or 120)
				if f then
					local spr = sprite(f)
					if spr[1] then portrait(spr[1], x + 3, y + 3, SIZE - 6, SIZE - 6)
					else say(f.name:sub(1, 9), x + SIZE / 2, y + SIZE / 2 + 6, 0.6, 0) end
					-- whose it is: yours, theirs, both
					if f.who ~= 'starter' and not (view and f.who == 'them') then
						plate(x + 3, y + SIZE - 17, SIZE - 6, 14, 0, 0, 0, 190)
						say(view and 'SAVED' or f.who == 'me' and 'YOURS' or f.who == 'both' and 'BOTH' or 'THEIRS', x + SIZE / 2, y + SIZE - 5, 0.48, 0, 230, 230, 240)
					end
				end
				frame(x, y, SIZE, SIZE, 1, 90, 84, 130)
				if theirs and f == theirs then
					local col = s.me == '1' and blue or orange
					frame(x, y, SIZE, SIZE, 4, col[1], col[2], col[3])
				end
				if i == at then
					local col = s.me == '2' and blue or orange
					local glow = picked and 4 or 3 + math.floor(tick / 10) % 2 * 2
					frame(x - 2, y - 2, SIZE + 4, SIZE + 4, glow, col[1], col[2], col[3])
				end
			end
		end
		if #list > ROWS * COLS then say(at .. ' / ' .. #list, X + COLS * (SIZE + GAP), Y - 8, 0.65, -1) end
		main.f_preloadTick(1)
		ui.hint = view and 'save' or picked and 'wait' or 'pick'
		refresh()
	end
end

local tips = {
	'Hold away from your opponent to block.',
	'No hit can take more than 30% of your health.',
	'OVERDRIVE full? Press ' .. (gameOption('Keys_P1.d') or 'e'):upper() .. ' (LB) to burst out of any attack!',
	'Press T in an online fight to chat.',
	'Each attack button picks a different colour.',
	'Drop characters into the chars folder to add them.',
	'A blocked attack is your chance to hit back.',
	'You can save friends\' characters: SETTINGS.',
}
local tip = 1

-- One frame of the loading screen.
local loadTick = 0
function online.loadingScreen(s)
	local _, by
	if online.loadingFor ~= (s.id1 or '') .. (s.id2 or '') then
		online.loadingFor = (s.id1 or '') .. (s.id2 or '')
		_, online.loadingBy = roster()
		tip = tip % #tips + 1
		loadTick = 0
	end
	by = online.loadingBy or {}
	loadTick = loadTick + 1
	back()
	local slide = math.max(0, 30 - loadTick) * 14
	for side = 1, 2 do
		local c, c2 = by[s['id' .. side] or ''], by[s['id' .. (side + 2)] or '']
		local col = side == 1 and orange or blue
		local x = side == 1 and 60 - slide or 760 + slide
		plate(x, 110, 460, 400, 14, 12, 30, 170)
		frame(x, 110, 460, 400, 4, col[1], col[2], col[3])
		if c then
			local spr = sprite(c)
			portrait(spr[2] or spr[1], x + 30, 125, c2 and 200 or 400, 300)
			if c2 then
				local spr2 = sprite(c2)
				portrait(spr2[2] or spr2[1], x + 230, 125, 200, 300)
			end
			say(c.name .. (c2 and '  +  ' .. c2.name or ''), x + 230, 462, c2 and 0.95 or 1.4, 0)
		end
		say(online.teamName(s, side), x + 230, 495, 1, 0, col[1] + 15, col[2] + 40, math.min(255, col[3] + 60))
	end
	say('VS', 640, 340, 3, 0)
	local pct = math.min(100, tonumber(s.pct or 100) or 100)
	plate(240, 566, 800, 18, 30, 28, 50, 230)
	plate(240, 566, 8 * pct, 18, 240, 70, 90)
	say((s.lines and s.lines[1]) or 'Loading fighters' .. ('.'):rep(math.floor(loadTick / 20) % 4), 240, 552, 0.85, 1)
	say('TIP:  ' .. tips[tip], 640, 640, 0.9, 0, 200, 200, 215)
	refresh()
end

-- Mortal Kombat style: whose life bar it is, right above the bar.
hook.add('loop', 'names', function()
	if not online.fighting or online.names == nil then return end
	local wide = gameWidth() / gameHeight() > 1.5
	local x = wide and 142 or 268
	local y = wide and 34 or 25
	for i = 1, 2 do
		local c = i == 1 and {255, 190, 120} or {140, 205, 255}
		local px, side = i == 1 and x or 1280 - x, i == 1 and 1 or -1
		say(online.names[i], px + 2, y + 2, 0.85, side, 0, 0, 0, 2)
		say(online.names[i], px, y, 0.85, side, c[1], c[2], c[3], 2)
	end
end)

-- 2v2 for up to four people: everybody's name over their fighter.
hook.add('loop', 'teamnames', function()
	if not online.team or roundState() < 2 or roundState() > 3 then return end
	local W = gameWidth() / gameHeight() > 1.5 and 1280 or 960
	for n = 1, 4 do
		if player(n) and life() > 0 then
			local k = 3 * cameraZoom()
			local tall = math.max(const('size.height'), -const('size.head.pos.y')) * 320 / localCoordX()
			local x = math.max((1280 - W) / 2 + 60, math.min((1280 + W) / 2 - 60, (1280 - W) / 2 + screenPosX() * k))
			local y = math.max(150, (screenPosY() - tall * 1.15) * k - 8) - (n > 2 and 22 or 0)
			local me, c = n == online.team.seat, n % 2 == 1 and {255, 175, 95} or {120, 200, 255}
			local name = me and 'YOU' or online.team.names[n] or ''
			if map('_team_gone') > 0 then name = name .. ' (BOT)' end
			say(name, x + 2, y + 2, me and 1 or 0.8, 0, 0, 0, 0, 2)
			say(name, x, y, me and 1 or 0.8, 0, me and 255 or c[1], me and 235 or c[2], me and 90 or c[3], 2)
		end
	end
end)

-- Tag teams: how to call the other one, for the first seconds and whenever
-- the teammate has just been swapped.
local hintTick = 0
hook.add('loop', 'taghint', function()
	if online.warm or start.p[1].teamMode ~= 3 then return end
	if roundState() < 2 then hintTick = 0 end
	hintTick = hintTick + 1
	local wide = gameWidth() / gameHeight() > 1.5
	if start.p[1].teamMode == 3 and hintTick < 480 then
		say((ui.pad and 'LT' or gameOption('Keys_P1.w'):upper()) .. ' = CALL TEAMMATE', 640, 650, 0.95, 0, 255, 215, 120, 2)
	end
end)

-- The download, top right, during a warm-up fight.
function online.warmBar(s)
	local wide = gameWidth() / gameHeight() > 1.5
	local x = wide and 900 or 760
	local pct = math.min(100, tonumber(s.pct or 0) or 0)
	rectSetLayerno(box, 2)
	plate(x, 118, 340, 58, 10, 8, 20, 190)
	plate(x + 14, 152, 312, 12, 40, 36, 64, 255)
	plate(x + 14, 152, 3.12 * pct, 12, 240, 70, 90, 255)
	rectSetLayerno(box, 0)
	say('WARM-UP:  ' .. (s.lines[1] or 'Loading') .. '  ' .. pct .. '%', x + 14, 143, 0.68, 1, 255, 255, 255, 2)
end

-- Boss powers, numbered as in balance.zss: map, name, what it does, colour.
online.powers = {
	{'_boss_armor', 'ARMOR', 'Hits do not stagger it. Break the armor!', {235, 190, 70}},
	{'_boss_speed', 'SUPER SPEED', 'Much faster', {90, 170, 255}},
	{'_boss_rage', 'BERSERK', 'Hits a lot harder', {255, 70, 60}},
	{'_boss_vampire', 'VAMPIRE', 'Heals when it hurts you', {200, 80, 220}},
	{'_boss_iron', 'IRON SKIN', 'Takes a third less damage', {255, 140, 50}},
	{'_boss_power', 'ENDLESS METER', 'Supers all the time', {110, 230, 120}},
	{'_boss_vanish', 'VANISH', 'Keeps turning invisible', {190, 190, 210}},
}
local big, had, t0 = nil, {}, 0
local function shout(a, b, c, time)
	big = {a = a, b = b or '', c = c or {255, 215, 120}, t = 0, time = time or 130}
	local c = motif.select_info.p1.cursor.done.default or motif.select_info.p1.cursor.done
	if c and c.snd then sndPlay(motif.Snd, c.snd[1], c.snd[2]) end
end
-- The overdrive meter: three bars that fill up when you get hit.
local od = {}
hook.add('loop', 'overdrive', function()
	if online.warm then return end
	local wide = gameWidth() / gameHeight() > 1.5
	local edge = wide and 22 or 186
	local mine = online.fighting and online.myChar or 1
	if roundState() < 2 then od = {} end
	if roundState() < 2 or roundState() > 3 then return end
	for n = 1, 4 do
		if player(n) and map('_boss') <= 0 then
			local v, on, name, tagged = map('_od'), map('_od_on'), displayName(), teamMode() == 'tag'
			-- in a tag team you play both, so the hint follows the one fighting
			local me = n == mine
			if tagged and not (online.coop(online.last or {}) and online.fighting) then me = (n - mine) % 2 == 0 and not standby() end
			local left, W = n % 2 == 1, 270
			local x, y = left and edge or 1280 - edge - W, n > 2 and 604 or 646
			local flash = math.floor(gameTime() / 8) % 2 == 0
			rectSetLayerno(box, 2)
			plate(x - 4, y - 4, W + 8, 22, 8, 8, 18, 210)
			for i = 0, 2 do
				local w = W / 3 - 4
				local k = on > 0 and math.max(0, math.min(1, on / 300 - i)) or math.max(0, math.min(1, v / 1000 - i))
				local bx = x + i * (W / 3) + 2
				plate(bx, y, w, 14, 40, 38, 60)
				if on > 0 then plate(bx, y, w * k, 14, flash and 210 or 90, 250, 255)
				elseif v >= 3000 then plate(bx, y, w, 14, 255, flash and 235 or 120, flash and 130 or 40)
				else plate(bx, y, w * k, 14, k >= 1 and 255 or 215, k >= 1 and 150 or 95, 40) end
			end
			rectSetLayerno(box, 0)
			local side, tx = left and 1 or -1, left and x or x + W
			if on > 0 then say('OVERDRIVE  ' .. math.ceil(on / 60), tx, y - 9, 0.75, side, 120, 230, 255, 2)
			elseif v >= 3000 then
				local key = ui.pad and 'LB' or gameOption('Keys_P1.d'):upper()
				say(me and 'PRESS ' .. key .. ' FOR OVERDRIVE!' or 'OVERDRIVE READY', tx, y - 9, me and flash and 0.8 or 0.7, side, 255, 225, 120, 2)
			end
			-- a new bar, all three, or go
			local bars, was = math.floor(v / 1000), od[n] or {bars = math.floor(v / 1000), on = on}
			if on > 0 and was.on <= 0 then shout(map('_od_burst') > 0 and 'BURST!' or 'OVERDRIVE!', name .. ' recharges for 15 seconds', {110, 230, 255}, 75)
			elseif bars > was.bars and me then snd(bars == 3 and 'done' or 'move') end
			od[n] = {bars = bars, on = on}
		end
	end
end)
hook.add('loop', 'boss', function()
	local b = online.boss
	if b == nil or online.warm or not player(2) then return end
	local rs = roundState()
	local wide = gameWidth() / gameHeight() > 1.5
	local broken, plates, mad, hp = map('_boss_broken'), map('_boss_plates'), map('_boss_mad'), life()
	if rs < 2 then
		t0 = 0
		had = {broken = 0, mad = 0, dead = false}
		return
	end
	if t0 == 0 and rs == 2 then
		t0 = 1
		shout(b.level and 'BOSS  LEVEL ' .. b.level or 'BOSS BATTLE', 'Beat it to unlock level ' .. ((b.level or 0) + 1), {255, 80, 70}, 170)
		if not b.level then big.b = 'You two against one' end
	end
	-- BOSS, floating over its head
	if hp > 0 and rs == 2 then
		local W = wide and 1280 or 960
		local k = 3 * cameraZoom() -- positions are in 240ths of the height
		local tall = math.max(const('size.height'), -const('size.head.pos.y')) * 320 / localCoordX()
		local bx = (1280 - W) / 2 + screenPosX() * k
		local by = math.max(150, (screenPosY() - tall * 1.15) * k - 14 + 4 * math.sin(gameTime() / 12))
		bx = math.max((1280 - W) / 2 + 50, math.min((1280 + W) / 2 - 50, bx))
		rectSetLayerno(box, 2)
		plate(bx - 44, by - 26, 88, 32, 255, 70, 60)
		plate(bx - 41, by - 23, 82, 26, 20, 8, 14)
		for i = 0, 3 do plate(bx - 8 + i * 2, by + 6 + i * 2, 16 - i * 4, 2, 255, 70, 60) end
		rectSetLayerno(box, 0)
		say('BOSS', bx, by - 2, 0.95, 0, 255, 90, 75, 2)
	end
	-- what just happened
	if mad > had.mad then
		local p = online.powers[b.powers[#b.powers]]
		shout('ENRAGED!', '+ ' .. p[2] .. ':  ' .. p[3], {255, 70, 60})
	elseif broken > 0 and had.broken <= 0 then
		shout('ARMOR BROKEN!', 'It takes extra damage. GO GO GO!', {110, 200, 255})
	elseif not had.dead and hp <= 0 then
		had.dead = true
		shout('BOSS DEFEATED!', b.level and 'LEVEL ' .. (b.level + 1) .. ' UNLOCKED' or 'What a team!', {255, 215, 90}, 400)
	end
	had.mad, had.broken = mad, broken
	-- its powers, under its life bar
	local right = wide and 1258 or 1098
	local y = 640 -- bottom right: the combo counter has the space under the bar
	for i, n in ipairs(b.powers) do
		local p = online.powers[n]
		local extra = i == #b.powers
		if not extra or mad > 0 then
			local c = p[4]
			local w = 190
			local s = p[2]
			if n == 1 and broken > 0 then s, c = 'BROKEN!', {110, 200, 255} end
			rectSetLayerno(box, 2)
			plate(right - w, y, w, 26, 10, 8, 20, 200)
			plate(right - 6, y, 6, 26, c[1], c[2], c[3])
			if n == 1 then -- how much armor is left
				local left = broken > 0 and broken / 300 or 1 - plates / 10
				plate(right - w, y + 22, (w - 6) * math.max(0, left), 4, c[1], c[2], c[3])
			end
			rectSetLayerno(box, 0)
			say(s, right - 14, y + 19, 0.68, -1, c[1], c[2], c[3], 2)
			y = y - 31
		end
	end
	if mad == 0 and rs == 2 then say('? at half health', right - 14, y + 20, 0.6, -1, 170, 170, 190, 2) end
end)
-- the big message slams in, then gets out of the way
hook.add('loop', 'shout', function()
	if roundState() < 2 then big = nil end
	if big then
		big.t = big.t + 1
		local k = big.t < 9 and 5 - big.t * 0.3 or 2.4
		local c = big.c
		if big.t < 5 then c = {255, 255, 255} end
		rectSetLayerno(box, 2)
		plate(0, 236, 1280, 104, 0, 0, 0, 130)
		plate(0, 236, 1280, 3, c[1], c[2], c[3])
		plate(0, 337, 1280, 3, c[1], c[2], c[3])
		rectSetLayerno(box, 0)
		say(big.a, 643, 297, k, 0, 0, 0, 0, 2)
		say(big.a, 640, 294, k, 0, c[1], c[2], c[3], 2)
		if big.t > 8 then say(big.b, 640, 328, 1, 0, 255, 255, 255, 2) end
		if big.t > big.time then big = nil end
	end
end)
