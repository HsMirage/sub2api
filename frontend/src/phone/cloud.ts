import Dexie, { type Table } from 'dexie'
import type { phoneAPI, PhoneState, ManifestEntry, RecordChange } from '@/api/phone'

export type Row = [string, unknown, unknown]
export type CloudStatus = 'loading' | 'synced' | 'saving' | 'pending' | 'conflict' | 'quota' | 'capacity' | 'failed'
enum Stage { Clean, Delete, Part, Row, Obsolete, Conflict }
interface CacheEntry extends RecordChange { stage: Stage; stamp: string; parent?: string; deleted?: boolean; stagedFor?: string }
type StagedPart = Pick<CacheEntry, 'name' | 'revision' | 'stamp' | 'stagedFor'>
interface Batch { id: string; edits: CacheEntry[] }
interface Draft { id: string; row: Row }
interface PhotoMessage { type: string; photoData?: string; photoRef?: string; photoBytes?: number }
interface PhotoIndex { row: Row; parts: string[] }
type API = ReturnType<typeof phoneAPI>
const bytes = (value: string) => new TextEncoder().encode(value).byteLength
const maxRecord = 4 * 1024 * 1024
const maxBatch = 8 * 1024 * 1024
const maxPhoto = 32 * 1024 * 1024
const photoURI = /^data:image\/(?:png|jpeg|webp);base64,/

// Only hash logical row names. Raw role names and chat text never enter URLs.
async function recordID(key: string, prefix: '0' | '1' | '2' = '0') {
  const raw = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(key)))
  return prefix + [...raw].map(byte => byte.toString(16).padStart(2, '0')).join('').slice(1)
}

function photoMessage(row: Row) {
  const message = (row[2] as {messageData?: PhotoMessage} | null)?.messageData
  return row[0] === 'chatMessages' && message?.type === 'mirage_photo' ? message : undefined
}

function photoIndex(value: string | null | undefined, name: string): PhotoIndex | undefined {
  if (!value?.startsWith('{"row":')) return
  const index: PhotoIndex = JSON.parse(value)
  const message = photoMessage(index.row)
  const size = message?.photoBytes ?? 0
  if (message?.photoRef !== name || message.photoData != null || size <= 0 || size > maxPhoto ||
    !Array.isArray(index.parts) || index.parts.length !== Math.ceil(size / maxRecord) ||
    !index.parts.every(key => /^2[0-9a-f]{63}$/.test(key))) throw new Error('图片索引无效')
  return index
}

// Attachments are split without breaking a UTF-16 surrogate pair. A replacement
// commits its new parts before the reference and removes old parts afterwards.
export async function encodeRow(row: Row): Promise<Map<string, string | null>> {
  const [table, id, value] = row
  const name = await recordID(JSON.stringify([table, id]))
  const records = new Map<string, string | null>()
  const message = photoMessage(row)
  if (message?.photoData) {
    const { photoData, ...rest } = message
    if (!photoURI.test(photoData) || photoData.length > maxPhoto) throw new Error('图片格式或大小无效')
    const metadata: Row = [table, id, { ...value as object, messageData: {
      ...rest, photoRef: name, photoBytes: photoData.length,
    } }]
    for (let start = 0; start < photoData.length; start += maxRecord) {
      const part = photoData.slice(start, start + maxRecord)
      records.set(await recordID(`${name}:${start}:${part}`, '2'), part)
    }
    return records.set(name, JSON.stringify({ row: metadata, parts: [...records.keys()] }))
  }
  const payload = value == null ? null : JSON.stringify(row)
  if (!payload || bytes(payload) <= maxRecord) return records.set(name, payload)
  for (let start = 0; start < payload.length;) {
    let end = Math.min(start + 1300000, payload.length)
    if (/^[\uD800-\uDBFF]$/.test(payload[end - 1])) end--
    const part = payload.slice(start, end)
    records.set(await recordID(`${name}:${start}:${part}`, '1'), part)
    start = end
  }
  return records.set(name, JSON.stringify({ parts: [...records.keys()] }))
}

function partsOf(value?: string | null): string[] {
  if (!value?.startsWith('{')) return []
  const { parts } = JSON.parse(value)
  const pattern = value.startsWith('{"row":') ? /^2[0-9a-f]{63}$/ : /^1[0-9a-f]{63}$/
  if (!Array.isArray(parts) || !parts.every(p => typeof p === 'string' && pattern.test(p))) throw new Error('云端文件索引无效')
  return parts
}

function groups<T extends {size: number}>(items: T[]) {
  const batches: T[][] = []
  let size = maxBatch
  for (const item of items) {
    if (!batches.length || size + item.size > maxBatch || batches[batches.length - 1].length >= 200) {
      batches.push([])
      size = 0
    }
    batches[batches.length - 1].push(item)
    size += item.size
  }
  return batches
}

export class PhoneCloud {
  private readonly db: Dexie
  private readonly cache: Table<CacheEntry, string>
  private readonly outbox: Table<Batch, string>
  private readonly drafts: Table<Draft, string>
  private readonly seen = new Map<string, string>()
  private readonly queue: Row[][] = []
  private photoQueue = Promise.resolve()
  private backup?: { stamps: Map<string, string>; drafts: string[]; staged: StagedPart[] }
  private receiving = Promise.resolve()
  private flushing: Promise<void> | null = null
  private timer?: ReturnType<typeof setTimeout>
  private closed = false
  private blocked?: CloudStatus
  constructor(
    userID: number, private api: Pick<API, 'manifest' | 'read' | 'save' | 'state'>,
    private onStatus: (status: CloudStatus) => void,
    private onSaved: (state: PhoneState) => void,
  ) {
    this.db = new Dexie(`mirage-phone-${userID}`)
    this.db.version(1).stores({ records: 'name, stage, parent', outbox: 'id', drafts: 'id' })
    this.cache = this.db.table('records')
    this.outbox = this.db.table('outbox')
    this.drafts = this.db.table('drafts')
  }
  private status(state: CloudStatus) {
    if (!this.closed) this.onStatus(state)
  }
  async open(restore: (rows: Row[]) => Promise<void>) {
    // A record can grow or disappear between manifest and read. Restart the
    // scan before publishing anything to the frame, with a bounded retry.
    for (let attempt = 0; !this.closed; attempt++) {
      try {
        await this.pull()
        break
      } catch (error) {
        const reason = (error as { reason?: string })?.reason
        if (attempt >= 2 || (reason !== 'PHONE_CONFLICT' && reason !== 'PHONE_INVALID')) throw error
      }
    }
    if (this.closed) return
    await this.restoreRows(restore)
    await this.flush()
  }

  private async pull() {
    // Collect candidates before the network request. A different tab may
    // commit a new row while this tab is still receiving a stale manifest.
    const removed = new Map<string, Pick<CacheEntry, 'revision' | 'stamp'>>()
    const pending = new Set<string>()
    await this.cache.each(item => {
      if (item.stage === Stage.Clean) removed.set(item.name, { revision: item.revision, stamp: item.stamp })
      else {
        pending.add(item.name)
        if (item.stage === Stage.Row) for (const key of partsOf(item.value)) pending.add(key)
      }
    })
    const manifest = new Map<string, ManifestEntry>()
    let after = 0
    while (!this.closed) {
      const batch = await this.api.manifest(after)
      const metadata: ManifestEntry[] = []
      for (const item of batch) {
        if (item.revision > (removed.get(item.name)?.revision ?? 0) && !pending.has(item.name)) {
          if (item.size === 0 || item.name.startsWith('2')) {
            metadata.push(item)
            manifest.delete(item.name)
          }
          else manifest.set(item.name, item)
        }
        removed.delete(item.name)
        after = item.revision
      }
      // Keep the server revision for CAS deletion without downloading pixels.
      if (metadata.length) await this.db.transaction('rw', this.cache, async () => {
        const current = await this.cache.bulkGet(metadata.map(item => item.name))
        const changed = metadata.filter((item, i) => !current[i] ||
          (current[i]?.stage === Stage.Clean && current[i].revision < item.revision))
        await this.cache.bulkPut(changed.map(({ name, revision, size }) => ({
          name, revision, value: null, deleted: size === 0, stage: Stage.Clean, stamp: crypto.randomUUID(),
        })))
      })
      if (batch.length < 1000) break
    }
    // Read only changed records. An unsent local edit is never overwritten by
    // a remote fetch; the server compares it with its own original revision.
    for (const batch of groups([...manifest.values()])) {
      if (this.closed) return
      const entries = await this.api.read(batch.map(row => row.name))
      const versions = new Map(entries.map(entry => [entry.name, entry.revision]))
      if (batch.some(item => versions.get(item.name) !== item.revision)) {
        throw Object.assign(new Error('清单已更新，请重新同步'), { reason: 'PHONE_CONFLICT' })
      }
      await this.db.transaction('rw', this.cache, async () => {
        for (const entry of entries) {
          const current = await this.cache.get(entry.name)
          if (!current || (current.stage === Stage.Clean && current.revision < entry.revision)) {
            await this.cache.put({ ...entry, stage: Stage.Clean, stamp: crypto.randomUUID() })
          }
        }
      })
    }
    await this.db.transaction('rw', this.cache, async () => {
      for (const [key, { stamp }] of removed) {
        if (!pending.has(key) && (await this.cache.get(key))?.stamp === stamp) await this.cache.delete(key)
      }
    })
  }

  private async restoreRows(restore: (rows: Row[]) => Promise<void>) {
    const names = await this.cache.where('name').startsWith('0').primaryKeys()
    for (let start = 0; start < names.length && !this.closed; start += 32) {
      const records = await this.cache.bulkGet(names.slice(start, start + 32))
      const rows: Row[] = []
      for (const item of records) {
        if (!item?.value) continue
        let value = item.value
        const photo = photoIndex(value, item.name)
        const parts = photo ? [] : partsOf(value)
        if (parts.length) {
          const pieces = await this.cache.bulkGet(parts)
          if (pieces.some(piece => !piece?.value)) throw new Error('文件尚未同步完成，请重试')
          value = pieces.map(p => p?.value).join('')
        }
        const row = photo?.row ?? JSON.parse(value)
        if (!Array.isArray(row) || row.length !== 3 || typeof row[0] !== 'string') throw new Error('云端记录格式错误')
        rows.push(row as Row)
        this.seen.set(item.name, item.stamp)
      }
      if (rows.length) await restore(rows)
    }
  }

  photo(name: string): Promise<string> {
    // One full image at a time. The caller owns the result, so neither a
    // resolved promise nor a second copy of each image stays in the cache.
    const task = this.photoQueue.then(() => this.readPhoto(name))
    this.photoQueue = task.then(() => undefined, () => undefined)
    return task
  }

  private async readPhoto(name: string) {
    await this.receiving
    if (this.closed || !/^0[0-9a-f]{63}$/.test(name)) throw new Error('图片引用无效')
    const root = await this.cache.get(name)
    const index = photoIndex(root?.value, name)
    if (!root || !index || this.seen.get(name) !== root.stamp) throw new Error('图片已更新或删除，请重新同步')
    const pieces: string[] = []
    for (let start = 0; start < index.parts.length; start += maxBatch / maxRecord) {
      if (this.closed) throw new Error('已退出聊天')
      const names = index.parts.slice(start, start + maxBatch / maxRecord)
      const local = await this.cache.bulkGet(names)
      const missing = names.filter((_, i) => !local[i]?.value)
      const remote = new Map((missing.length ? await this.api.read(missing) : []).map(part => [part.name, part.value]))
      for (const [i, key] of names.entries()) {
        const piece = local[i]?.value ?? remote.get(key)
        if (!piece || await recordID(`${name}:${(start + i) * maxRecord}:${piece}`, '2') !== key) {
          throw new Error('图片尚未同步完成，请重试')
        }
        pieces.push(piece)
      }
    }
    const data = pieces.join('')
    const current = await this.cache.get(name)
    if (this.closed || !photoURI.test(data) || data.length !== photoMessage(index.row)?.photoBytes ||
      current?.stamp !== root.stamp || current.revision !== root.revision) throw new Error('图片已更新，请重新同步')
    return data
  }

  enqueue(rows: Row[]) {
    if (this.closed) return
    this.queue.push(rows)
    this.receive()
  }
  private stop(status: CloudStatus) {
    this.blocked = status
    this.status(status)
  }
  private receive() {
    if (!this.blocked) this.status('saving')
    this.receiving = this.receiving.then(async () => {
      while (this.queue.length && this.blocked !== 'failed') {
        const rows = this.queue[0]
        await this.store(rows)
        this.queue.shift()
        if ((this.blocked === 'quota' || this.blocked === 'capacity' || this.blocked === 'conflict') && rows.some(row => row[2] == null)) {
          this.blocked = undefined
        }
      }
      if (this.closed || this.blocked) return
      clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.flush(), 140)
    }).catch(() => this.stop('failed'))
  }

  private async store(rows: Row[]) {
    const encoded = await Promise.all(rows.map(encodeRow))
    const updated = new Map<string, string | undefined>()
    let conflict = false
    await this.db.transaction('rw', this.cache, this.drafts, async () => {
      for (const [index, items] of encoded.entries()) {
        const name = [...items.keys()].find(key => key.startsWith('0'))!
        let value = items.get(name)!
        const current = await this.cache.get(name)
        const message = photoMessage(rows[index])
        const previous = photoIndex(current?.value, name)
        if (message?.photoRef && !message.photoData) {
          if (message.photoRef !== name || !previous) {
            await this.drafts.add({ id: crypto.randomUUID(), row: rows[index] })
            conflict = true
            continue
          }
          const row = rows[index]
          const metadata: Row = [row[0], row[1], { ...row[2] as object,
            messageData: { ...message, photoBytes: photoMessage(previous.row)?.photoBytes },
          }]
          value = JSON.stringify({ row: metadata, parts: previous.parts })
        }
        if ((current?.value ?? null) === value) {
          updated.set(name, current?.value ? current.stamp : undefined)
          continue
        }
        // Compare the version the frame actually displayed, even when another
        // tab has already uploaded its edit and cleared the pending flag.
        const expected = updated.has(name) ? updated.get(name) : this.seen.get(name)
        if ((current?.value ? current.stamp : undefined) !== expected) {
          await this.drafts.add({ id: crypto.randomUUID(), row: rows[index] })
          conflict = true
          continue
        }
        const kept = new Set(partsOf(value))
        for (const [key, piece] of items) {
          if (key === name) continue
          const prior = await this.cache.get(key)
          if (prior?.value === piece) continue
          if (key.startsWith('2') && prior?.stage === Stage.Clean && !prior.deleted) {
            // An in-flight replacement can share a prefix with the old image.
            // Keep that data for offline export without uploading it again.
            await this.cache.update(key, { value: piece })
            continue
          }
          await this.cache.put({ name: key, value: piece, revision: prior?.revision ?? 0,
            stage: Stage.Part, stamp: crypto.randomUUID(), stagedFor: name })
        }
        for (const key of partsOf(current?.value)) {
          if (kept.has(key)) continue
          const prior = await this.cache.get(key)
          if (prior) await this.cache.put({ ...prior, parent: name, value: null,
            stage: Stage.Obsolete, stamp: crypto.randomUUID() })
        }
        // Delete the root before its parts (keys begin with 0 and 1/2 respectively).
        // Include older parts left over from an unsent replacement.
        if (value == null || current?.stage === Stage.Delete) {
          await this.cache.where('parent').equals(name).modify({ stage: value == null ? Stage.Delete : Stage.Obsolete })
        }
        const stamp = crypto.randomUUID()
        await this.cache.put({ name, value, revision: current?.revision ?? 0, stamp,
          stage: value == null ? Stage.Delete : Stage.Row })
        updated.set(name, value == null ? undefined : stamp)
      }
    })
    for (const [key, stamp] of updated) {
      if (stamp) this.seen.set(key, stamp)
      else this.seen.delete(key)
    }
    if (conflict) this.stop('conflict')
  }

  async flush() {
    await this.receiving
    if (this.closed || this.blocked) return
    if (!this.flushing) this.flushing = this.upload().finally(() => { this.flushing = null })
    await this.flushing
  }

  private nextBatch() {
    // Freeze exactly one request per account until acknowledged. An edit made
    // during a disconnect must not replace the payload needed for a safe retry.
    return this.db.transaction('rw', this.outbox, this.cache, async () => {
      const previous = await this.outbox.toCollection().first()
      if (previous) return previous
      let size = 0
      let deleting = false
      const edits = await this.cache.where('stage').between(Stage.Delete, Stage.Conflict).until(item => {
        if (item.stage === Stage.Delete) deleting = true
        if (deleting && item.stage !== Stage.Delete) return true
        if (item.value) size += bytes(item.value)
        return size > maxBatch
      }).limit(200).toArray()
      if (!edits.length) return
      const batch = { id: crypto.randomUUID(), edits }
      await this.outbox.add(batch)
      return batch
    })
  }

  private async remoteVersions(names: Set<string>) {
    const found = new Map<string, ManifestEntry>()
    let after = 0
    while (!this.closed) {
      const page = await this.api.manifest(after)
      for (const item of page) {
        if (names.has(item.name)) found.set(item.name, item)
        after = item.revision
      }
      if (page.length < 1000) return found
    }
    throw new Error('已退出聊天')
  }

  private async isolateDeletes(batch: Batch) {
    const versions = await this.remoteVersions(new Set(batch.edits.map(item => item.name)))
    const conflicts = batch.edits.filter(edit => {
      const current = versions.get(edit.name)
      return current && current.size > 0 && current.revision !== edit.revision
    })
    if (!conflicts.length) return false
    await this.db.transaction('rw', this.cache, this.outbox, async () => {
      if (!await this.outbox.get(batch.id)) return
      for (const edit of conflicts) {
        const current = await this.cache.get(edit.name)
        if (current?.stamp !== edit.stamp) continue
        const root = edit.parent ?? edit.name
        // Hold the whole attachment, including chunks outside the failed
        // batch. Other roots may still be deleted while this one is reviewed.
        await this.cache.where('name').equals(root).and(item => item.stage === Stage.Delete)
          .modify({ stage: Stage.Conflict })
        await this.cache.where('parent').equals(root).and(item => item.stage === Stage.Delete)
          .modify({ stage: Stage.Conflict })
      }
      await this.outbox.delete(batch.id)
    })
    return true
  }

  private async upload(): Promise<void> {
    let batch: Batch | undefined
    try {
      while (!this.closed && !this.blocked) {
        const receiving = this.receiving
        await receiving
        if (this.closed || this.blocked) return
        batch = await this.nextBatch()
        if (!batch) {
          const conflicts = await this.drafts.count() || await this.cache.where('stage').equals(Stage.Conflict).count()
          if (this.receiving !== receiving) continue
          if (conflicts) this.stop('conflict')
          else if (!this.blocked) this.status('synced')
          return
        }
        const { id, edits } = batch
        this.status('saving')
        const state = await this.api.save(edits.map(({name, value, revision}) => ({name, value, revision})))
        await this.db.transaction('rw', this.cache, this.outbox, async () => {
          // A different tab may already have acknowledged this exact request.
          if (!(await this.outbox.where('id').equals(id).count())) return
          for (const edit of edits) {
            const item = await this.cache.get(edit.name)
            const revision = state.written[edit.name]
            if (revision == null) throw new Error('缺少同步回执')
            if (!item) continue
            if (item.stamp !== edit.stamp) await this.cache.update(edit.name, { revision })
            else if (edit.value == null) {
              // Keep the deletion revision as the base for an intentional
              // recreation. A different tab holding the old row still conflicts.
              await this.cache.put({ name: edit.name, value: null, revision, deleted: true,
                stage: Stage.Clean, stamp: edit.stamp })
            }
            else {
              await this.cache.put({ ...item, revision, stage: Stage.Clean })
              // Preserve uploaded chunks until the final reference commits.
              // A partial upload may still need an offline backup on conflict.
              const parts = edit.stage === Stage.Row ? partsOf(edit.value) : []
              if (parts.length) {
                await this.cache.where('name').anyOf(parts)
                  .and(part => part.stage === Stage.Clean).modify(part => {
                    delete part.stagedFor
                    if (part.name.startsWith('2')) part.value = null
                  })
              }
            }
          }
          await this.outbox.delete(id)
        })
        batch = undefined
        if (!this.closed) this.onSaved(state)
      }
    } catch (error) {
      if (this.closed) return
      const reason = (error as {reason?:string})?.reason
      if (batch && (reason === 'PHONE_QUOTA' || reason === 'PHONE_CONFLICT' || reason === 'PHONE_CAPACITY')) {
        if (reason === 'PHONE_CONFLICT' && batch.edits[0].stage === Stage.Delete) {
          try {
            if (await this.isolateDeletes(batch)) return this.upload()
          } catch {
            this.stop('pending')
            return
          }
        }
        await this.outbox.delete(batch.id)
        if (batch.edits[0].stage !== Stage.Delete && await this.cache.where('stage').equals(Stage.Delete).count()) {
          return this.upload()
        }
        this.stop(reason === 'PHONE_QUOTA' ? 'quota' : reason === 'PHONE_CAPACITY' ? 'capacity' : 'conflict')
      } else this.stop('pending')
    }
  }
  async retry() {
    if (this.blocked === 'conflict') return
    this.blocked = undefined
    if (this.queue.length) this.receive()
    await this.flush()
  }
  async exportPending() {
    await this.receiving
    return this.db.transaction('r', this.cache, this.drafts, async () => {
      const drafts = await this.drafts.toArray()
      const edits = drafts.length ? [] : await this.cache.where('stage').above(Stage.Clean).toArray()
      const stamps = new Map(edits.map(item => [item.name, item.stamp]))
      const parts = edits.filter(item => item.name.startsWith('0')).flatMap(item => partsOf(item.value))
      const saved = (await this.cache.bulkGet(parts.filter(key => !stamps.has(key))))
        .filter((item): item is CacheEntry => !!item)
      const staged = [...edits, ...saved].filter(item => item.stagedFor && item.revision > 0)
        .map(({ name, revision, stamp, stagedFor }) => ({ name, revision, stamp, stagedFor }))
      this.backup = { stamps, drafts: drafts.map(draft => draft.id), staged }
      return [...edits, ...saved, ...drafts]
    })
  }

  private async releaseStaged(staged: StagedPart[]) {
    if (!staged.length) return
    const parents = new Set(staged.map(entry => entry.stagedFor!))
    const versions = await this.remoteVersions(parents)
    for (const parent of parents) {
      const version = versions.get(parent)
      const root = version?.size ? (await this.api.read([parent]))[0]
        : { name: parent, revision: version?.revision ?? 0, value: null }
      if (!root || root.name !== parent || root.revision !== (version?.revision ?? 0)) {
        throw new Error('云端已变更，请重新备份')
      }
      const referenced = new Set(partsOf(root.value))
      const unused = staged.filter(item => item.stagedFor === parent && !referenced.has(item.name))
      // Chunk names include the root's hash. Resubmitting that unchanged root
      // in the same CAS transaction protects against a concurrent replacement.
      for (let start = 0; start < unused.length; start += 199) {
        const deletes = unused.slice(start, start + 199).map(({ name, revision }) => ({ name, revision, value: null }))
        await this.api.save([root, ...deletes])
      }
    }
  }
  async discardPending() {
    await this.receiving
    const backup = this.backup
    if (!backup) return
    if (await this.outbox.count()) return
    for (const [name, stamp] of backup.stamps) {
      if ((await this.cache.get(name))?.stamp !== stamp) throw new Error('本机记录已变更，请重新备份')
    }
    await this.releaseStaged(backup.staged)
    await this.db.transaction('rw', this.cache, this.drafts, this.outbox, async () => {
      await this.drafts.bulkDelete(backup.drafts)
      if (await this.outbox.count()) return
      for (const part of backup.staged) {
        if ((await this.cache.get(part.name))?.stamp === part.stamp) await this.cache.delete(part.name)
      }
      for (const [name, stamp] of backup.stamps) {
        const item = await this.cache.get(name)
        if (item?.stamp === stamp && item.stage !== Stage.Clean) await this.cache.delete(name)
      }
    })
    this.backup = undefined
  }
  async close() {
    this.closed = true
    clearTimeout(this.timer)
    await this.receiving
    await this.flushing
    this.db.close()
  }
}
