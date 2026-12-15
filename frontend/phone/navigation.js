/* global currentChatCharacter, characters, groupChats, chatMessages, isPinned, apiSettings,
   showToast, isWaitingForReply, getRandomColor, saveCharacters, db, phoneMessageKey,
   contacts, saveContacts, showGreetingSelectionModal, startChat, showCharacterForm,
   gotoHome, switchChatTab, openMyFavorites, openMyBookshelf, openMyWallet, openCompanionStats,
   switchWorldbookTab, personas, showApp, showPersonaForm, createGroupChat */
/* exported skyEmpty, showGroupChatSelector, mountMirageNavigation */

// All actions and text are fixed by the application. No user content in this markup.
function skyEmpty(kind) {
  const cards = {
    global: ['book', '给故事一个起点', '这里的世界观会应用到所有角色。', '写下全局设定', 'onWorldbookAddClick()'],
    local: ['book', '给角色一个专属世界', '写下只对指定角色生效的背景和规则。', '写下局部设定', 'onWorldbookAddClick()'],
    persona: ['bunny', '这次你想成为谁？', '用头像、名字和自我介绍创建聊天身份。', '新建面具', 'showPersonaForm()'],
    anniversary: ['date', '记下第一个纪念日', '从初次相遇开始，看看一起走过了多少天。', '添加纪念日', 'showAnniversaryForm()'],
    appointment: ['date', '还没有约定', '安排下一次见面的时间和地点。', '添加约定', 'showAppointmentForm()'],
    messages: ['letter', '第一封短信', '选一位伙伴，聊聊今天发生的事。', '写短信', 'showNewMessageForm()'],
    chat: ['letter', '从一句问候开始', '写下第一条消息，聊聊今天发生的事。'],
    moments: ['camera', '记录今天的瞬间', '写下近况，或分享一张喜欢的照片。', '发布动态', 'showPublishMoment()'],
    forum: ['friends', '从一个话题开始', '给论坛取个名字，和伙伴们聊聊共同的兴趣。', '创建论坛', 'showCreateForumScreen()'],
    memory: ['jar', '翻开记忆瓶', '选择角色，查看你们的故事和重要片段。', '选择角色', "document.getElementById('memory-character-select').focus()"],
    record: ['jar', '还没有记忆', '添加一条希望角色一直记住的事。', '添加核心记忆', 'showAddCoreMemoryForm()'],
    search: ['jar', '没有匹配的记忆', '试试其他关键词或筛选条件。'],
    favorites: ['star', '你的收藏还空着', '长按聊天消息，选择收藏，就能在这里重读。', '回到消息', 'window.goToInbox()'],
    bookshelf: ['book', '书架上还没有书', '从设备中选择一本 TXT 电子书。', '选择电子书', 'triggerBookUpload()'],
    emoji: ['cat', '收藏喜欢的表情', '从设备中选择图片添加到表情包。', '上传表情', 'triggerEmojiUpload()'],
  }
  const [icon, title, hint, label, action] = cards[kind]
  return `<div class="sky-empty"><i aria-hidden="true" class="mirage-sticker ${icon}"></i><h3>${title}</h3><p>${hint}</p>${action ? `<button type="button" onclick="${action}">${label}</button>` : ''}</div>`
}

// Use a real screen for the complete workflow so a partially filled group
// never remains over another page. Only retain the draft during inline creation.
let groupDraft
function showGroupChatSelector(draft) {
  window.closeMirageOverlays()
  showApp('group-builder')
  const form = document.getElementById('group-form')
  const name = form.querySelector('#group-chat-name')
  name.value = draft?.name || ''
  const submit = form.querySelector('#create-group-button')
  const status = form.querySelector('#group-status')
  const choice = (item, type, field, selected) => {
    const label = document.createElement('label')
    label.className = 'sky-choice'
    const input = document.createElement('input')
    input.type = type
    input.name = field
    input.value = item.id
    input.checked = selected
    const source = item.avatarUrl || item.avatar || ''
    const hasPhoto = /^data:image\/(?:png|jpeg|gif|webp);base64,/.test(source)
    const avatar = document.createElement(hasPhoto ? 'img' : 'b')
    if (hasPhoto) { avatar.src = source; avatar.alt = '' }
    else { avatar.className = 'initial'; avatar.textContent = item.name.slice(0, 1) }
    const copy = document.createElement('span')
    const title = document.createElement('b')
    const bio = document.createElement('small')
    title.textContent = item.name
    bio.textContent = item.description || item.bio || ''
    copy.append(title, bio)
    label.append(avatar, copy, input)
    return label
  }
  const identity = draft?.identity || personas[0]?.id
  form.querySelector('#group-personas').replaceChildren(...personas.map(item => choice(item, 'radio', 'identity', item.id === identity)))
  form.querySelector('#group-chat-members').replaceChildren(...characters.map(item => choice(item, 'checkbox', 'member', draft?.members.includes(item.id) || false)))
  const read = () => ({
    name: name.value.trim(),
    identity: personas.find(p => String(p.id) === form.querySelector('input[name=identity]:checked')?.value)?.id,
    members: [...form.querySelectorAll('input[name=member]')].flatMap((input, index) => input.checked ? [characters[index].id] : []),
  })
  const update = () => {
    const value = read()
    const count = value.members.length
    status.textContent = !value.identity ? '先新建一个面具，作为你的群聊身份。' : `已选 ${count} 位伙伴，请选择 2 至 20 位。`
    submit.disabled = !value.name || !value.identity || count < 2 || count > 20
  }
  form.oninput = update
  form.querySelector('#group-add-persona').onclick = () => { groupDraft = read(); showPersonaForm() }
  form.querySelector('#group-add-character').onclick = () => { groupDraft = read(); showCharacterForm() }
  submit.onclick = async () => {
    if (submit.disabled) return
    const value = read()
    submit.disabled = true
    try {
      await createGroupChat(value.identity, value.members)
    } catch {
      showToast('群聊创建失败，请检查数据后重试。', 'error')
      update()
    }
  }
  update()
}

window.mountMirageNavigation = function mountMirageNavigation(notify) {
  const element = id => document.getElementById(id)
  const show = id => window.showApp(id)
  const current = () => [...document.querySelectorAll('.app-screen')].filter(node =>
    node.style.display === 'flex' || node.style.display === 'block').at(-1)?.id || 'home'
  let previous = ''
  const report = () => {
    const screen = current()
    if (previous !== screen) {
      previous = screen
      notify('screen', { screen, chat: currentChatCharacter?.id })
    }
  }
  const monitor = new MutationObserver(report)
  document.querySelectorAll('.app-screen').forEach(node => monitor.observe(node, { attributes: true, attributeFilter: ['style'] }))
  report()
  for (const placeholder of document.querySelectorAll('[data-sky-empty]')) {
    placeholder.innerHTML = skyEmpty(placeholder.dataset.skyEmpty)
  }
  window.goToInbox = () => { gotoHome(); notify('inbox-tab') }
  window.closeMirageOverlays = () => {
    for (const overlay of document.querySelectorAll('.modal, .modal-overlay')) {
      if (overlay.style.display !== 'none') overlay.style.display = 'none'
    }
    document.querySelectorAll('#persona-selection-modal, #theme-preview-modal, #memory-share-modal, #global-memory-modal').forEach(node => node.remove())
    groupDraft = undefined
  }
  window.resumeGroupBuilder = () => {
    if (!groupDraft) return false
    showGroupChatSelector(groupDraft)
    return true
  }
  document.addEventListener('keydown', event => {
    if (event.key !== 'Enter' && event.key !== ' ') return
    const target = event.target
    if (!target.matches('[role="button"][tabindex="0"],[role="tab"][tabindex="0"]') || target.matches('button')) return
    event.preventDefault()
    target.click()
  })
  const summary = message => {
    if (!message) return ''
    if (message.isEmoji) return '表情'
    const content = message.content
    const text = typeof content === 'string' ? content : Array.isArray(content) ? content.find(x => x.type === 'text')?.text : content?.text
    return String(text || '图片或附件').replace(/<[^>]+>/g, '').slice(0, 120)
  }
  function publishInbox() {
    const chats = [...characters, ...groupChats].filter(item => item?.id).map(item => {
      const list = chatMessages[item.id] || []
      const last = list.at(-1)
      return { id: item.id, name: item.name, bio: item.bio?.slice(0, 60), avatar: item.avatarUrl || item.avatar,
        group: Boolean(item.isGroup), pinned: isPinned(item.id), last: summary(last), date: last?.timestamp || 0 }
    })
    notify('inbox', chats)
  }
  window.publishMirageInbox = publishInbox
  window.refreshPhotoStatus = () => window.updatePhotoStatus(currentChatCharacter?.id)
  window.updatePhoneHeader = person => {
    window.updatePhotoStatus(person.id)
    const avatar = element('mirage-avatar')
    const source = person.avatarUrl || person.avatar || ''
    avatar.textContent = person.name?.slice(0, 1) || '幻'
    avatar.style.backgroundImage = ''
    if (/^data:image\/(?:png|jpeg|gif|webp);base64,/.test(source)) {
      avatar.style.backgroundImage = `url("${source}")`
      avatar.textContent = ''
    }
    element('model-name').textContent = apiSettings.model || '选择聊天模型'
    notify('active', person.id)
  }
  element('book-cover-file').addEventListener('change', event => {
    const input = event.target
    const file = input.files[0]
    if (!file) return
    if (!/^image\/(?:jpeg|png|webp)$/.test(file.type) || file.size > 3 * 1024 * 1024) {
      showToast('请选择小于 3 MB 的 JPG、PNG 或 WebP 图片。', 'warning')
      input.value = ''
      return
    }
    const reader = new FileReader()
    reader.onload = () => { element('book-cover-input').value = reader.result }
    reader.readAsDataURL(file)
  })
  function updateMode() {
    const manual = localStorage.getItem('replyMode') === 'manual'
    const smartBtn = element('smart-reply-btn')
    const modeBtn = element('mode-button')
    if (smartBtn) smartBtn.hidden = !manual
    if (modeBtn) {
      modeBtn.textContent = manual ? '手动回复' : '自动回复'
      modeBtn.classList.toggle('is-manual', manual)
    }
  }
  const toolsPanel = element('tools-panel')
  const toggleToolsBtn = element('toggle-tools-btn')
  if (toolsPanel && toggleToolsBtn) {
    const syncToolsState = () => {
      const open = toolsPanel.style.display !== 'none' && toolsPanel.style.display !== ''
      toggleToolsBtn.classList.toggle('is-open', open)
      toggleToolsBtn.setAttribute('aria-expanded', String(open))
    }
    new MutationObserver(syncToolsState).observe(toolsPanel, { attributes: true, attributeFilter: ['style', 'class'] })
    syncToolsState()
  }
  window.changeReplyMode = () => {
    localStorage.setItem('replyMode', localStorage.getItem('replyMode') === 'manual' ? 'auto' : 'manual')
    updateMode()
    showToast(localStorage.getItem('replyMode') === 'manual' ? '发送多条消息后，点气泡获取回复' : '发送消息后自动获取回复', 'success')
  }
  updateMode()
  publishInbox()
  if (currentChatCharacter) window.updatePhoneHeader(currentChatCharacter)
  window.mirageNavigate = async payload => {
    if (isWaitingForReply && (payload.type === 'chat' || payload.type === 'preset')) {
      showToast('请等当前角色回复后再切换', 'warning')
      return
    }
    window.closeMirageOverlays()
    if (payload.type === 'chat' || payload.type === 'preset') {
      let person = [...characters,...groupChats].find(c => c.id === payload.id)
      if (!person && payload.type === 'preset') {
        person = { id: payload.id, name: payload.name, bio: payload.bio, avatarUrl: payload.avatar, groupId: 'my_friends', greetings: [], color: getRandomColor() }
        characters.push(person)
        await saveCharacters()
        const message = { id: `welcome-${person.id}`, sender: 'received', content: payload.greeting, isGreeting: true, timestamp: Date.now() }
        chatMessages[person.id] = [message]
        await db.chatMessages.put({ id: phoneMessageKey(person.id,message), characterId: person.id, messageData: message, originalMessageId: message.id, messageOrder: 0, timestamp: message.timestamp })
      }
      if (!person) return
      if (!person.isGroup && !contacts.includes(person.id)) { contacts.push(person.id); await saveContacts() }
      if (!person.isGroup && !chatMessages[person.id]?.length && person.greetings?.length) {
        if (await showGreetingSelectionModal(person) === false) return
      }
      await startChat(person)
      publishInbox()
    } else if (payload.type === 'new') {
      showCharacterForm()
    } else if (payload.type === 'edit') {
      showCharacterForm(payload.id)
    } else if (payload.type === 'home') {
      gotoHome()
      publishInbox()
    } else if (payload.type === 'tab') {
      show('chat-screen')
      switchChatTab(payload.id)
    } else if (payload.type === 'group') {
      showGroupChatSelector()
    } else if (payload.type === 'favorites') {
      await openMyFavorites()
    } else if (payload.type === 'screen') {
      if (payload.id === 'bookshelf-screen') {
        await openMyBookshelf()
      } else if (payload.id === 'wallet-screen') {
        await openMyWallet()
      } else if (payload.id === 'companion-stats-screen') {
        await openCompanionStats()
      } else {
        show(payload.id)
        if (payload.id === 'worldbook-screen') switchWorldbookTab('global')
      }
    }
    report()
  }
}
