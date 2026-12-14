// Reading a saved image is a cloud read. It must never call a generation model.
const supportedImage = /^data:image\/(?:png|jpeg|webp);base64,/

export function attachPhoto(bubble, message, read) {
  const image = document.createElement('img')
  image.className = 'message-image mirage-photo'
  image.alt = message.photoCaption || '角色发来的图片'
  image.loading = 'lazy'
  if (supportedImage.test(message.photoData)) {
    image.src = message.photoData
    bubble.replaceChildren(image)
    return
  }
  if (!message.photoRef) return
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'photo-placeholder'
  button.textContent = '查看图片'
  bubble.replaceChildren(button)
  const observer = new IntersectionObserver(entries => {
    if (!button.isConnected) observer.disconnect()
    else if (entries.some(entry => entry.isIntersecting)) void load()
  })
  async function load() {
    if (button.disabled) return
    observer.disconnect()
    button.disabled = true
    button.textContent = '正在读取图片…'
    try {
      const src = await read(message.photoRef)
      if (!button.isConnected) return
      if (!supportedImage.test(src)) throw new Error('图片格式不正确')
      image.src = src
      button.replaceWith(image)
    } catch {
      button.textContent = '图片未加载，点此重试'
      button.disabled = false
    }
  }
  button.onclick = load
  observer.observe(button)
}

// Work on the exported copy only. A full backup must include the image bytes
// even if the user has never scrolled to that message on this device.
export async function exportPhotos(rows, read) {
  for (const row of rows) {
    const message = row.messageData
    if (message?.type !== 'mirage_photo' || !message.photoRef) continue
    const src = await read(message.photoRef)
    if (!supportedImage.test(src)) throw new Error('图片读取失败，请重新同步后导出')
    message.photoData = src
    delete message.photoRef
    delete message.photoBytes
  }
  return rows
}
