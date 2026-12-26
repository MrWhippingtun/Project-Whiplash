-- Online modes and extra settings. Talks to the launcher through small text
-- files in save/online, because the game itself has no networking for lobbies.
online = {seq = 0, winner = -1}
local DIR = 'save/online/'

local function send(cmd)
	online.seq = online.seq + 1
	local name = string.format('%scmd%06d', DIR, online.seq)
	local f = io.open(name .. '.tmp', 'w')
	if f == nil then return end
	f:write(cmd)
	f:close()
	os.rename(name .. '.tmp', name .. '.txt')
end

local function state()
	local f = io.open(DIR .. 'state.txt', 'r')
	if f == nil then return online.last or {lines = {}} end
	local txt = f:read('*a')
	f:close()
	if not txt or not txt:match('\nend%s*$') then return online.last or {lines = {}} end
	local s = {lines = {}}
	for l in txt:gmatch('[^\r\n]+') do
		local k, v = l:match('^(%w+)=(.*)$')
		if k == 'line' then
			table.insert(s.lines, v)
		elseif k then
			s[k] = v
		end
	end
	online.last = s
	return s
end

local function draw(lines, hint)
	local m = motif[main.group]
	clearColor(motif[main.background].bgclearcolor[1], motif[main.background].bgclearcolor[2], motif[main.background].bgclearcolor[3])
	bgDraw(motif[main.background].BGDef, 0)
	bgDraw(motif[main.background].BGDef, 1)
	rectDraw(m.textinput.overlay.RectData)
	textImgReset(m.textinput.TextSpriteData)
	textImgSetPos(m.textinput.TextSpriteData, 90, 330)
	local k = math.min(1, 12 / math.max(1, #lines))
	textImgSetScale(m.textinput.TextSpriteData, k, k)
	textImgSetText(m.textinput.TextSpriteData, table.concat(lines, '\\n'))
	textImgDraw(m.textinput.TextSpriteData)
	main.f_preloadTick(1)
	ui.hint = hint or 'menu'
	refresh()
end

local origGame = game
function game(...)
	local w, c = origGame(...)
	online.winner = getWinnerTeam()
	if w ~= nil and w >= 1 then online.winner = w end
	online.played = true
	return w, c
end

local origSelect = start.f_selectScreen
function start.f_selectScreen(...)
	if online.single and online.played then return false end
	if online.picked then
		start.f_selectReset(true)
		for side = 1, 2 do
			local ref = online.picked.refs[side]
			start.p[side].numChars, start.p[side].teamMode = 1, 0
			start.p[side].t_selected = {{ref = ref, pal = start.f_selectPal(ref, online.picked.pals[side]), pn = start.f_getPlayerNo(side, 1)}}
			start.p[side].t_selTemp = {}
		end
		main.stageMenu = false
		return true
	end
	return origSelect(...)
end

-- The engine's own screens read (and forget) the warning first, so remember it.
local realWarning = getSessionWarning
function getSessionWarning(...)
	local t = realWarning(...)
	if t ~= nil and t ~= '' then online.warning = t end
	return t
end
local function warned()
	getSessionWarning()
	return online.warning ~= nil
end

online.send, online.state, online.draw = send, state, draw

-- Characters were chosen before the match: skip the engine's own select screen.
local function pickedFight(s)
	if (s.char1 or '') == '' or (s.char2 or '') == '' then return nil end
	local d = {stage = s.stage, refs = {}, pals = {tonumber(s.pal1) or 1, tonumber(s.pal2) or 1}}
	for i = 1, 2 do
		local def = s['char' .. i]
		if main.t_charDef[def:lower()] == nil then
			main.f_addChar(def .. ', order = 0, ordersurvival = 0, exclude = 1', true, false)
		end
		d.refs[i] = main.t_charDef[def:lower()]
		if d.refs[i] == nil then return nil end
	end
	return d
end

local origLaunch = launchFight
function launchFight(data)
	if online.picked and (online.picked.stage or '') ~= '' then
		data = data or {}
		data.stage = online.picked.stage
	end
	return origLaunch(data)
end

-- The two players fight side by side against two computer fighters.
local realRoster = start.f_makeRoster
local function botMatch()
	main.coop, main.makeRoster, main.exitSelect = true, true, true
	main.cpuSide = {false, true}
	main.selectMenu[2] = false
	main.orderSelect = {false, false}
	main.numSimul = {2, 2}
	for side = 1, 2 do
		main.teamMenu[side].single, main.teamMenu[side].tag, main.teamMenu[side].turns = false, false, false
		main.teamMenu[side].simul = true
	end
	start.f_makeRoster = function()
		local t = main.t_randomChars
		return {{t[math.random(1, #t)], t[math.random(1, #t)]}}
	end
end

local function playMatch(s)
	local host = s.role == 'host'
	local t0 = os.time()
	online.winner, online.played, online.single, online.warning = -1, false, s.single == '1', nil
	online.names = (s.name1 or '') ~= '' and {s.name1, s.name2 or ''} or nil
	if online.names and (s.kind == 'bots' or s.kind == 'botsq') then online.names = {s.name1 .. ' & ' .. (s.name2 or ''), 'BOTS'} end
	online.picked = pickedFight(s)
	if online.picked then motif.vs_screen.time = 150 end -- they already saw who it is
	online.locked = {}
	for n in (s.locked or ''):gmatch('[^|]+') do table.insert(online.locked, n) end
	local tagMin, tagMax = gameOption('Options.Tag.Min'), gameOption('Options.Tag.Max')
	local bots, team = s.kind == 'bots' or s.kind == 'botsq', s.kind ~= nil and s.kind:match('^tag') or s.kind ~= nil and s.kind:match('^bots')
	if team then
		modifyGameOption('Options.Tag.Min', 2)
		modifyGameOption('Options.Tag.Max', 2)
	end
	-- The engine gives the guest the host's value when the match syncs.
	local delay = tonumber(s.delay)
	if delay and delay >= 1 then modifyGameOption('Netplay.Rollback.FrameDelay', delay) end
	-- The engine refuses to start unless both players have the same of these, so
	-- online matches always use the standard ones. Yours come back afterwards.
	local mine = {}
	for k, v in pairs({['Video.FightAspectWidth'] = -1, ['Video.FightAspectHeight'] = -1, ['Netplay.RollbackNetcode'] = true,
		-- the stock 3 seconds is too short for a PC that stops to load a big stage
		['Netplay.Rollback.DisconnectTimeout'] = 10000, ['Netplay.Rollback.DisconnectNotifyStart'] = 2000}) do
		mine[k] = gameOption(k)
		modifyGameOption(k, v)
	end
	local function restore()
		for k, v in pairs(mine) do modifyGameOption(k, v) end
	end
	enterNetPlay(host and '' or '127.0.0.1')
	local tick = 0
	while not connected() do
		tick = tick + 1
		if tick % 10 == 0 then
			local n = state()
			if n.mode ~= 'play' or n.n ~= s.n or os.time() - t0 > 60 then
				exitNetPlay()
				restore()
				send('result ' .. s.n .. ' nolink')
				return
			end
		end
		if esc() or (ui and ui.padB()) then
			esc(false)
			exitNetPlay()
			restore()
			send('leave')
			return
		end
		if online.picked then
			s.pct, s.lines = 100, {'Connecting the fight...'}
			online.loadingScreen(s)
		else
			draw({'Get ready!', '', 'You  VS  ' .. (s.vs or '?')})
		end
	end
	replayRecord('save/replays/' .. os.date('%Y-%m-%d_%Hh%Mm%Ss') .. '.replay')
	local fine, synced = pcall(synchronize)
	if fine and synced then
		-- The engine copies the other player's settings here, including lines of
		-- Lua code. Put those back so a hacked game can't run code on this PC.
		modifyGameOption('Common.Lua', {'loop()'})
		modifyGameOption('Common.Modules', {})
		main.f_clearShuffleTables()
		do
			main.f_default()
			local f = main.t_itemname.netplayversus({{itemname = 'netplayversus'}}, 1)
			for side = 1, 2 do -- online is one on one; team modes are offline
				main.teamMenu[side].simul = false
				main.teamMenu[side].tag = false
				main.teamMenu[side].turns = false
				main.teamMenu[side].single = true
			end
			if bots then botMatch()
			elseif team then -- 2v2: each player runs a team of two
				for side = 1, 2 do
					main.teamMenu[side].single = false
					main.teamMenu[side].simul = false
					main.teamMenu[side].turns = false
					main.teamMenu[side].tag = true
				end
			end
			online.fighting = true
			online.chatStart()
			f()
			online.fighting = false
			start.f_makeRoster = realRoster
			online.chatReset()
			main.f_default()
		end
	end
	local r
	if online.winner == 1 or online.winner == 2 then
		r = ((online.winner == 1) == (host or bots)) and 'win' or 'loss'
	elseif online.winner == 0 then
		r = 'draw'
	else -- nobody finished: whoever got disconnected on didn't quit
		r = (not (fine and synced) and 'nosync') or (warned() and 'left') or 'quit'
	end
	replayStop()
	exitNetPlay()
	exitReplay()
	getSessionWarning()
	online.single, online.picked, online.names = false, nil, nil
	online.locked = {}
	modifyGameOption('Options.Tag.Min', tagMin)
	modifyGameOption('Options.Tag.Max', tagMax)
	restore()
	esc(false)
	send('result ' .. s.n .. ' ' .. r)
	bgReset(motif[main.background].BGDef)
	playBgm({source = 'motif.title', interrupt = true})
end

-- Runs one online session (lobby screens and matches) until it ends.
function online.session(cmd)
	local s0 = state()
	local before = s0.id
	if cmd then send(cmd) end
	local t0, done, tick, s = os.time(), {}, 0, s0
	local hot
	resetKey()
	while true do
		tick = tick + 1
		if tick % 8 == 0 then s = state() end
		local fresh = cmd == nil or s.id ~= before
		if not fresh and os.time() - t0 > 6 then
			main.f_warning('Online play needs the launcher.\nClose this and open the game with its own\nprogram, not Ikemen_GO.exe.', motif[main.group], motif[main.background])
			return
		end
		if fresh and s.mode == 'restart' then
			os.exit(0)
		elseif fresh and (s.mode == 'pick' or s.mode == 'view') then
			s = online.pickScreen(s)
			if s == nil then -- left
				s = state()
				before, cmd, t0 = s.id, 'leave', os.time()
			end
		elseif fresh and s.mode == 'loading' then
			online.loadingScreen(s)
			if esc() or ui.padB() then
				esc(false)
				send('leave')
				before, cmd, t0 = s.id, 'leave', os.time()
			end
		elseif fresh and s.mode == 'play' and not done[s.n] then
			done[s.n] = true
			playMatch(s)
			resetKey()
			s = state()
		elseif fresh and (s.mode == 'over' or s.mode == 'idle') then
			local l, t1 = {}, os.time()
			for _, v in ipairs(s.lines) do table.insert(l, v) end
			table.insert(l, '')
			table.insert(l, 'Press ENTER or START')
			resetKey()
			while #s.lines > 0 do
				draw(l)
				local _, press = ui.line(#l)
				if os.time() - t1 >= 2 and (press or esc() or (ui and ui.padB()) or getInput(-1, motif[main.group].menu.done.key)) then break end
			end
			esc(false)
			resetKey()
			send('ok')
			return
		else
			local shown = {}
			for _, v in ipairs(fresh and #s.lines > 0 and s.lines or {'One moment...'}) do table.insert(shown, v) end
			-- the "ready" and "leave" lines work as buttons for the mouse
			local over, press = ui.line(#shown)
			if over ~= nil then hot = over end
			local what = hot and shown[hot] and (shown[hot]:match('^ESC') or shown[hot]:match('^Press ENTER'))
			if what then shown[hot] = '> ' .. shown[hot] end
			draw(shown)
			if esc() or ui.padB() or (press and what == 'ESC') then
				esc(false)
				send('leave')
				before, cmd, t0 = s.id, 'leave', os.time()
			elseif getInput(-1, motif[main.group].menu.done.key) or (press and what == 'Press ENTER') then
				send('ready')
				sndPlay(motif.Snd, motif[main.group].cursor.move.snd[1], motif[main.group].cursor.move.snd[2])
				resetKey()
			end
		end
	end
end

-- A typing screen: what you type is shown large, right under the question.
-- Returns '' when cancelled.
function online.ask(title, note, default)
	local text, tick = default or '', 0
	resetKey()
	while true do
		tick = tick + 1
		local row, press = ui.line(7)
		if esc() or ui.padB() or (press and row == 7) then
			esc(false)
			text = ''
			break
		elseif getKey('RETURN') or getKey('KP_ENTER') or (press and row == 6) then
			break
		elseif getKey('BACKSPACE') then
			text = text:sub(1, -2)
		else
			local new = getKey('INSERT') and getClipboardString() or getKeyText() or ''
			text = (text .. new:gsub('[^%w_#@%-]', '')):sub(1, 24)
		end
		resetKey()
		online.draw({title, note or '', '', '>  ' .. text .. (tick % 40 < 24 and '_' or ''), '', 'OK', 'CANCEL'}, 'type')
	end
	resetKey()
	resetTokenGuard() -- the ENTER that ends this must not press the menu row again
	return text
end
local ask = online.ask

for item, cmd in pairs({oranked = 'ranked', oquick = 'quick', okoth = 'koth', ofriend = 'friend', ocustom = 'custom', otag = 'tag', otagq = 'tagq', obots = 'bots', obotsq = 'botsq'}) do
	main.t_itemname[item] = function(t, i)
		main.f_waitForPreloads(true)
		online.session(cmd)
		return nil
	end
end
main.t_itemname.ojoin = function(t, i)
	main.f_waitForPreloads(true)
	-- a code you just copied is filled in already
	local clip = (getClipboardString() or ''):upper():match('^%s*(%w%w%w%w%-%w%w%w%w)%s*$') or ''
	local c = ask('TYPE THE ROOM CODE', 'It looks like ABCD-2345.', clip)
	if c ~= '' then online.session('join ' .. c:gsub('[\r\n]', '')) end
	return nil
end
main.t_itemname.oname = function(t, i)
	local c = ask('TYPE YOUR PLAYER NAME')
	if c ~= '' then send('name ' .. c:gsub('[\r\n]', '')) end
	return nil
end

-- Characters only one of the two players has: grey boxes nobody can pick.
online.locked = {}
local lockRect = rectNew()
rectSetColor(lockRect, 96, 96, 104)
rectSetAlpha(lockRect, 200, 56)
rectSetLayerno(lockRect, 2)
rectSetLocalcoord(lockRect, 1280, 720)
hook.add('start.f_selectScreen', 'locked', function()
	if #online.locked == 0 then return end
	local si, n = motif.select_info, 0
	local w, h = si.cell.size[1], si.cell.size[2]
	local txt = motif.title_info.textinput.TextSpriteData
	for row = 1, si.rows do
		for col = 1, si.columns do
			local c = start.f_selGrid((row - 1) * si.columns + col)
			if (c == nil or c.char == nil) and n < #online.locked then
				n = n + 1
				local g = start.t_grid[row][col]
				local x, y = si.pos[1] + g.x, si.pos[2] + g.y
				rectSetWindow(lockRect, x, y, x + w, y + h)
				rectUpdate(lockRect)
				rectDraw(lockRect)
				textImgReset(txt)
				textImgSetLayerno(txt, 2)
				textImgSetPos(txt, x + 5, y + h / 2)
				textImgSetScale(txt, w / 170, w / 170)
				textImgSetText(txt, online.locked[n]:sub(1, 11) .. '\\nLOCKED')
				textImgDraw(txt)
			end
		end
	end
end)

-- Continue a session after the launcher swapped the character set.
local first = true
hook.add('main.menu.loop', 'online', function()
	if not first then return end
	first = false
	-- keep only this game's own menu entries (the engine adds its defaults)
	if main.menu.submenu.menuoffline ~= nil then
		for i = #main.menu.items, 1, -1 do
			local n = main.menu.items[i].itemname
			if not (n == 'menuonline' or n == 'menuoffline' or n == 'replay' or n == 'oname' or n == 'ofriendlist' or n == 'omods' or n == 'options' or n == 'exit') then
				table.remove(main.menu.items, i)
			end
		end
	end
	if state().resume == '1' then
		main.f_waitForPreloads(true)
		bgReset(motif[main.background].BGDef)
		online.session(nil)
	end
end)

--;=== extra settings ===
local function cycle(list, cur, dir)
	local at = 1
	for i, v in ipairs(list) do if v[1] == cur then at = i end end
	return list[(at - 1 + dir) % #list + 1]
end
local function dirPressed()
	if getInput(-1, motif.option_info.menu.add.key, motif.option_info.menu.done.key) then return 1 end
	if getInput(-1, motif.option_info.menu.subtract.key) then return -1 end
end
local cams = {{0, 'Normal', 0, false}, {0.8, 'Far', 0.9, true}, {0.75, 'Farther', 0.85, true}}
local sizes = {{0, 'Default'}, {960, '960x540'}, {1280, '1280x720'}, {1600, '1600x900'}, {1920, '1920x1080'}, {2560, '2560x1440'}, {3840, '3840x2160'}}
local function near(list, v)
	for _, x in ipairs(list) do if math.abs(x[1] - v) < 0.001 then return x end end
	return list[1]
end
options.t_vardisplay.camera = function() return near(cams, gameOption('Debug.ForceStageZoomout'))[2] end
local function keeping()
	local f = io.open(DIR .. 'social.txt', 'r')
	local t = f and f:read('*a') or ''
	if f then f:close() end
	return t:match('\nkeep=1\n') ~= nil
end
local keepNow
options.t_vardisplay.keepchars = function()
	if keepNow == nil then keepNow = keeping() end
	return keepNow and 'Yes' or 'No'
end
options.t_itemname.keepchars = function(t, item, cursorPosY, moveTxt)
	if dirPressed() then
		sndPlay(motif.Snd, motif.option_info.cursor.move.snd[1], motif.option_info.cursor.move.snd[2])
		options.t_vardisplay.keepchars()
		keepNow = not keepNow
		send('keep ' .. (keepNow and 'on' or 'off'))
		t.items[item].vardisplay = options.t_vardisplay.keepchars()
	end
	return true
end
options.t_vardisplay.windowsize = function() return near(sizes, gameOption('Video.WindowWidth'))[2] end
options.t_itemname.camera = function(t, item, cursorPosY, moveTxt)
	local d = dirPressed()
	if d then
		sndPlay(motif.Snd, motif.option_info.cursor.move.snd[1], motif.option_info.cursor.move.snd[2])
		local c = cycle(cams, near(cams, gameOption('Debug.ForceStageZoomout'))[1], d)
		modifyGameOption('Debug.ForceStageZoomout', c[1])
		modifyGameOption('Debug.ForceStageZoomin', c[3])
		modifyGameOption('Debug.ForceStageAutoZoom', c[4])
		t.items[item].vardisplay = options.t_vardisplay.camera()
		options.modified = true
	end
	return true
end
options.t_itemname.windowsize = function(t, item, cursorPosY, moveTxt)
	local d = dirPressed()
	if d then
		sndPlay(motif.Snd, motif.option_info.cursor.move.snd[1], motif.option_info.cursor.move.snd[2])
		local w = cycle(sizes, near(sizes, gameOption('Video.WindowWidth'))[1], d)[1]
		modifyGameOption('Video.WindowWidth', w)
		modifyGameOption('Video.WindowHeight', math.floor(w * 9 / 16))
		t.items[item].vardisplay = options.t_vardisplay.windowsize()
		options.modified = true
		options.needReload = true
	end
	return true
end
