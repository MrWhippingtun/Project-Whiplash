-- ACCOUNT and FRIENDS screens. Loads after online.lua; the launcher does the
-- work and answers in save/online/social.txt.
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

local last = {friends = {}}
local function read(file)
	local f = io.open(DIR .. file, 'r')
	if f == nil then return nil end
	local t = f:read('*a')
	f:close()
	if t and t:match('\nend%s*$') or t == 'end\n' then return t end
end

local function social()
	local t = read('social.txt')
	if t == nil then return last end
	local s = {friends = {}}
	for l in t:gmatch('[^\r\n]+') do
		local k, v = l:match('^(%w+)=(.*)$')
		if k == 'friend' then
			local key, st, name = v:match('^(%x+)|(%a+)|(.*)$')
			if key then table.insert(s.friends, {key = key, state = st, name = name}) end
		elseif k then
			s[k] = v
		end
	end
	last = s
	return s
end

local draw = online.draw

-- A list with a cursor. build() returns title lines and {label, function}
-- rows; a function returning true closes the screen.
local function screen(build, every, poll)
	local at, tick = 1, 0
	local m = motif[main.group]
	resetKey()
	while true do
		tick = tick + 1
		if poll and tick % every == 0 then send(poll) end
		local head, rows = build()
		table.insert(rows, {'BACK', function() return true end})
		at = math.max(1, math.min(at, #rows))
		-- mouse: which row is it on?
		local top, clicked = math.max(1, at - 7), false
		local n = #head + 1 + math.min(#rows - top + 1, 10)
		local line, press = ui.line(n)
		if line ~= nil and line > #head + 1 then
			local new = top + line - #head - 2
			if new ~= at then sndPlay(motif.Snd, m.cursor.move.snd[1], m.cursor.move.snd[2]) end
			at, clicked = math.min(new, #rows), press
		end
		if esc() then
			esc(false)
			break
		elseif clicked then
			resetKey()
			if rows[at][2]() then break end
		elseif getInput(-1, m.menu.next.key) then
			at = at % #rows + 1
			resetKey()
		elseif getInput(-1, m.menu.previous.key) then
			at = (at - 2) % #rows + 1
			resetKey()
		elseif getInput(-1, m.menu.done.key) then
			resetKey()
			if rows[at][2]() then break end
		end
		local l = {}
		for _, v in ipairs(head) do table.insert(l, v) end
		table.insert(l, '')
		local first = clicked and top or math.max(1, line ~= nil and top or at - 7)
		for i = first, math.min(#rows, first + 9) do
			table.insert(l, (i == at and '> ' or '   ') .. rows[i][1])
		end
		draw(l)
	end
	resetKey()
end

local function accountScreen()
	send('acct show')
	screen(function()
		local s = social()
		local head = {'ACCOUNT', s.account or 'Not signed in (only needed for online)'}
		if s.account then
			-- the public key is what goes into owner.txt
			table.insert(head, 'Key: ' .. s.pub:sub(1, 32))
			table.insert(head, '     ' .. s.pub:sub(33))
		end
		table.insert(head, s.note or '')
		local rows = {{s.account and 'SWITCH ACCOUNT' or 'SIGN IN', function()
			send('acct login')
		end}}
		if s.account then
			table.insert(rows, {'SIGN OUT', function() send('acct logout') end})
		end
		if s.owner then
			table.insert(rows, {'PUBLISH UPDATE', function() send('publish') end})
		end
		return head, rows
	end)
end

local labels = {invite = 'invites you!', online = 'online', offline = 'offline', asked = 'request sent', wants = 'wants to be friends', met = 'played recently', blocked = 'blocked'}

local function friendScreen()
	send('friends open')
	screen(function()
		local s = social()
		local rows = {}
		for _, f in ipairs(s.friends) do
			table.insert(rows, {f.name .. '  - ' .. (labels[f.state] or ''), function()
				local go = nil
				screen(function()
					local opts = {}
					local function add(label, cmd, joins)
						table.insert(opts, {label, function()
							local c = 'friend ' .. cmd .. ' ' .. f.key
							if joins then go = c else send(c) end
							return true
						end})
					end
					if f.state == 'invite' then add('ACCEPT INVITE', 'join', true) end
					if f.state == 'online' or f.state == 'offline' or f.state == 'invite' then add('INVITE TO FRIEND MATCH', 'invite', true) end
					if f.state == 'met' or f.state == 'wants' or f.state == 'blocked' then add(f.state == 'blocked' and 'UNBLOCK AND ADD' or 'ADD FRIEND', 'add') end
					if f.state ~= 'met' then add('REMOVE', 'remove') end
					if f.state ~= 'blocked' then add('BLOCK', 'block') end
					return {f.name}, opts
				end)
				if go then
					main.f_waitForPreloads(true)
					online.session(go) -- sends it, then shows the lobby
					return true
				end
			end})
		end
		local head = {'FRIENDS', s.account or 'Sign in first: ACCOUNT on the main menu', s.note or ''}
		if s.account and #rows == 0 then table.insert(head, 'Play someone online, then add them here.') end
		return head, rows
	end, 900, 'friends poll')
end

main.t_itemname.oname = function(t, i)
	main.f_waitForPreloads(true)
	accountScreen()
	return nil
end
main.t_itemname.ofriends = function(t, i)
	main.f_waitForPreloads(true)
	friendScreen()
	return nil
end
