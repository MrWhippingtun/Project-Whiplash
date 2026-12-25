-- The mod page: pick characters and stages to download, or remove them.
local function poll(old, want)
	local t0 = os.time()
	while true do
		local s = online.state()
		if s.id ~= old and s.mode ~= 'lobby' then return s end
		online.draw(s.id ~= old and #s.lines > 0 and s.lines or {'One moment...'})
		if esc() then esc(false) return nil end
		if s.id == old and os.time() - t0 > 6 then return nil end
	end
end

main.t_itemname.omods = function(t, i)
	main.f_waitForPreloads(true)
	resetKey()
	local cur, id = 1, online.state().id
	online.send('mods')
	local s = poll(id)
	while s ~= nil and s.mode == 'mods' do
		local rows = {}
		for _, l in ipairs(s.lines) do
			local f = {}
			for x in (l .. '|'):gmatch('([^|]*)|') do table.insert(f, x) end
			table.insert(rows, f)
		end
		local extra = #rows + 1
		cur = math.max(1, math.min(cur, extra))
		local out = {'MODS', ''}
		local first = math.max(1, math.min(cur - 3, #rows - 6))
		for n = first, math.min(#rows, first + 6) do
			local f = rows[n]
			table.insert(out, (n == cur and '>  ' or '    ') .. f[2] .. '  by ' .. f[3] .. '   (' .. f[4] .. ', ' .. f[5] .. ')   ' .. (f[6] == 'have' and '[ADDED]' or ''))
		end
		table.insert(out, (cur == extra and '>  ' or '    ') .. 'Open the characters folder (drop new ones in here)')
		table.insert(out, '')
		table.insert(out, s.note ~= nil and s.note ~= '' and s.note or 'ENTER = add or remove      ESC = back')
		online.draw(out)
		local m = motif[main.group].menu
		local line, press = ui.line(#out)
		local clicked = false
		if line ~= nil and line > 2 and line <= #out - 2 then
			local new = math.min(first + line - 3, extra)
			if new ~= cur then sndPlay(motif.Snd, motif[main.group].cursor.move.snd[1], motif[main.group].cursor.move.snd[2]) end
			cur, clicked = new, press
		end
		if esc() or getInput(-1, m.cancel.key) then
			esc(false)
			online.send('ok')
			resetKey()
			break
		elseif getInput(-1, m.next.key) then
			cur = cur % extra + 1
			sndPlay(motif.Snd, motif[main.group].cursor.move.snd[1], motif[main.group].cursor.move.snd[2])
		elseif getInput(-1, m.previous.key) then
			cur = (cur - 2) % extra + 1
			sndPlay(motif.Snd, motif[main.group].cursor.move.snd[1], motif[main.group].cursor.move.snd[2])
		elseif clicked or getInput(-1, m.done.key) then
			resetKey()
			if cur == extra then
				online.send('mods folder')
			else
				id = online.state().id
				online.send('mods pick ' .. rows[cur][1])
				s = poll(id)
			end
		end
	end
	return nil
end

-- PLAY OFFLINE first makes sure newly dropped-in characters are loaded.
hook.add('main.menu.loop', 'added', function()
	local sub = main.menu.submenu.menuoffline
	if sub == nil or sub.loop == nil or sub.wrapped then return end
	local open = sub.loop
	sub.wrapped = true
	sub.loop = function(...)
		online.session('offline')
		return open(...)
	end
	if online.state().open == '1' then -- the game just reopened to load them
		main.f_waitForPreloads(true)
		open()
	end
end)
