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
			local key, st, name, user = v:match('^(%x+)|(%a+)|([^|]*)|(.*)$')
			if key then table.insert(s.friends, {key = key, state = st, name = name, user = user}) end
		elseif k then
			s[k] = v
		end
	end
	last = s
	return s
end

-- The custom characters switch: the launcher remembers it for next time.
local custom = nil
function online.custom(flip)
	if custom == nil then custom = social().custom == '1' end
	if flip then
		custom = not custom
		send('cust ' .. (custom and 'on' or 'off'))
	end
	return custom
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

local ask = online.ask

local function accountScreen()
	send('acct show')
	screen(function()
		local s = social()
		local head = {'ACCOUNT', 'Not signed in (only needed for online)'}
		if s.account then
			head[2] = 'Username: ' .. (s.user or '') .. '     Others see: ' .. s.account
			-- the public key is what goes into owner.txt
			table.insert(head, 'Key: ' .. s.pub:sub(1, 32))
			table.insert(head, '     ' .. s.pub:sub(33))
		end
		table.insert(head, s.note or '')
		local rows = {{s.account and 'SWITCH ACCOUNT' or 'SIGN IN / CREATE ACCOUNT', function()
			send('acct login')
		end}}
		if s.account then
			table.insert(rows, 1, {'CHANGE DISPLAY NAME', function()
				local n = ask('TYPE YOUR NEW DISPLAY NAME', '3 to 14 letters or numbers.')
				if n ~= '' then send('acct name ' .. n) end
			end})
			table.insert(rows, {'SIGN OUT', function() send('acct logout') end})
		end
		if s.owner then
			table.insert(rows, {'PUBLISH UPDATE', function() send('publish') end})
		end
		return head, rows
	end)
end

local labels = {invite = 'INVITES YOU!', online = 'online', offline = 'offline', asked = 'request sent', wants = 'wants to be friends', met = 'played recently', blocked = 'blocked'}

-- join an invite, or invite somebody, and show the lobby
local function go(cmd)
	main.f_waitForPreloads(true)
	online.session(cmd)
	return true
end

local function friendScreen()
	send('friends open')
	screen(function()
		local s = social()
		local rows = {}
		for _, f in ipairs(s.friends) do
			local who = f.name
			if f.user ~= '' and f.user:lower() ~= f.name:lower() then who = who .. '  (@' .. f.user .. ')' end
			table.insert(rows, {who .. '  - ' .. (labels[f.state] or ''), function()
				-- one press does the obvious thing; everything else is in the second menu
				if f.state == 'invite' then return go('friend join ' .. f.key) end
				local cmd = nil
				screen(function()
					local opts = {}
					local function add(label, c, starts)
						table.insert(opts, {label, function()
							if starts then cmd = 'friend ' .. c .. ' ' .. f.key else send('friend ' .. c .. ' ' .. f.key) end
							return true
						end})
					end
					if f.state == 'online' or f.state == 'offline' then add('INVITE TO A FIGHT', 'invite', true) end
					if f.state == 'online' then add('VIEW CHARACTERS', 'look', true) end
					if f.state == 'wants' then add('ACCEPT FRIEND REQUEST', 'add') end
					if f.state == 'met' or f.state == 'blocked' then add(f.state == 'blocked' and 'UNBLOCK AND ADD' or 'ADD FRIEND', 'add') end
					if f.state ~= 'met' then add('REMOVE', 'remove') end
					if f.state ~= 'blocked' then add('BLOCK', 'block') end
					return {who, labels[f.state] or ''}, opts
				end)
				if cmd then return go(cmd) end
			end})
		end
		if s.account then
			table.insert(rows, {'+ ADD FRIEND BY USERNAME', function()
				local n = ask("TYPE YOUR FRIEND'S USERNAME", 'They can see it at the top of their own FRIENDS screen.')
				if n ~= '' then send('friend name ' .. n) end
			end})
			table.insert(rows, {'CUSTOM CHARACTERS IN FIGHTS:  ' .. (online.custom() and 'ON' or 'OFF'), function() online.custom(true) end})
			table.insert(rows, {'+ MAKE A ROOM WITH A CODE', function() return go('friend') end})
		end
		local head = {'FRIENDS', s.account and ('Your username is ' .. (s.user or '') .. '. Friends add you with it.') or 'Sign in first: ACCOUNT on the main menu', s.note or ''}
		return head, rows
	end)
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
main.t_itemname.ofriendlist = main.t_itemname.ofriends

-- An invite or request pops up on top of any menu.
local tick, toastFor, seen, inviter = 0, 0, nil, nil
function online.menuTick() -- every frame of the main menus, called by ui.lua
	tick = tick + 1
	if tick % 20 == 0 then
		local s = social()
		inviter = nil
		for _, f in ipairs(s.friends) do
			if f.state == 'invite' then inviter = f break end
		end
		if inviter == nil and s.note ~= nil and s.note ~= seen and (s.note:match('wants to be friends') or s.note:match('now your friend')) then
			toastFor = 420
		end
		seen = s.note
	end
	toastFor = math.max(0, toastFor - 1)
	if inviter then
		ui.toast = inviter.name .. ' invites you to fight!   ' .. (ui.pad and 'Y' or 'TAB') .. ' = join'
		if getKey('TAB') or ui.padY() then
			local key = inviter.key
			inviter, ui.toast = nil, nil
			resetKey()
			go('friend join ' .. key)
		end
	elseif toastFor > 0 then
		ui.toast = seen
	end
end
