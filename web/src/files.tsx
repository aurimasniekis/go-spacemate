import * as React from 'react'
import { Button, Dialog, Text, formatBytes } from '@aurimasniekis/ts-x-ui'
import { ApiError } from '@aurimasniekis/ts-x-ui/api'
import { FileDropzone, FileInput, useFileUpload } from '@aurimasniekis/ts-x-ui/inputs'
import { useQuery } from '@tanstack/react-query'
import { Download, File as FileIcon, ImageOff, RotateCw } from 'lucide-react'
import { api, client, type Schemas } from '@/api'

export type StoredFile = Schemas['FilesFile']

/**
 * The files that go with the next message, or with a task: `kept` are those of the
 * task that stay, `had` those it had. They are uploaded as they are added.
 */
export function useAttachments(task?: { kept: string[]; had: number }) {
  const limits = useQuery({ queryKey: ['file-limits'], queryFn: ({ signal }) => api.get('/files/limits', { signal }) }).data
  const uploads = useFileUpload<StoredFile>({ path: '/files', field: 'file', multiple: true, concurrency: 2, maxSize: limits?.file_bytes })
  const { items } = uploads
  const most = task ? limits?.task_files : limits?.message_files
  const kept = task?.kept ?? []
  const count = kept.length + items.length
  const failed = items.filter((i) => i.status === 'failed')
  const coming = items.filter((i) => i.status === 'waiting' || i.status === 'uploading')
  const [bad] = failed
  const problem =
    // A task that has more than the limit allows today keeps them.
    most && count > Math.max(most, task?.had ?? 0)
      ? `A ${task ? 'task' : 'message'} may have at most ${most} files. Remove some.`
      : bad && (failed.length === 1 ? `“${short(bad.file.name)}” was not uploaded. Try it again or remove it.` : `“${short(bad.file.name)}” and ${failed.length - 1} more were not uploaded. Try them again or remove them.`)
  const [next] = coming
  return {
    ...uploads,
    problem,
    /** Why it cannot be sent yet, as far as the files are the reason. */
    reason: problem ?? (next && `Wait for ${coming.length === 1 ? `“${short(next.file.name)}”` : `${coming.length} files`} to upload.`),
    /** An error of a send, with the file it is about by its name. */
    explain: (error: unknown): never => {
      throw named(error, items, task && kept.length)
    },
    /** Every file has arrived, so it can be sent. */
    ready: !problem && items.every((i) => i.status === 'done'),
    ids: [...kept, ...items.flatMap((i) => (i.result ? [i.result.id] : []))],
    /** Takes out the files that were sent. What was added meanwhile stays. */
    sent: (ids: string[]) => items.filter((i) => i.result && ids.includes(i.result.id)).forEach((i) => uploads.remove(i.id)),
  }
}

export type Attachments = ReturnType<typeof useAttachments>

/** A file name that leaves room for the rest of a sentence, with its ending. */
function short(name: string) {
  const c = Array.from(name)
  return c.length <= 44 ? name : `${c.slice(0, 28).join('')}…${c.slice(-12).join('')}`
}

/** `kept` is how many files of a task come before the uploads; undefined: they go with a message. */
function named(error: unknown, items: { file: File; result?: StoredFile }[], kept?: number) {
  if (!(error instanceof ApiError)) return error
  for (const field of error.fields) {
    const at = /^body\.file_ids\[(\d+)\]$/.exec(field.field)
    // As `ids` above counts them.
    const item = at && items.filter((i) => i.result)[Number(at[1]) - (kept ?? 0)]
    if (!item) continue
    const name = short(item.file.name)
    const text =
      field.message === 'sent_already'
        ? kept === undefined
          ? `“${name}” was sent already, so your message may have arrived. Look at the conversation before you send again.`
          : `“${name}” is in a task already, so your proposal may have arrived. Look at the board before you propose again.`
        : field.message === 'used_elsewhere'
          ? `“${name}” is in a ${kept === undefined ? 'task' : 'conversation'} already. Remove it and add it again to use it here too.`
          : `“${name}” is not there any more. Remove it and add it again.`
    return new ApiError(error.status, error.code, text, { requestId: error.requestId })
  }
  return error
}

/** The button that chooses files. On a phone it offers the camera and the pictures. */
export function AttachButton({ files, disabled, label }: { files: Attachments; disabled?: boolean; label?: boolean }) {
  if (label)
    return (
      <FileInput multiple disabled={disabled} onFiles={files.add} aria-label="Add files" className="justify-self-start">
        Add files
      </FileInput>
    )
  return (
    <FileInput multiple disabled={disabled} onFiles={files.add} aria-label="Add files" className="shrink-0 gap-0 px-2">
      <span className="sr-only">Add files</span>
    </FileInput>
  )
}

/** What a form needs to take files that are dropped on it or pasted into it. */
export const takesFiles = (add: (files: FileList) => void) => ({
  // Without this a file dropped here would open in place of the page.
  onDragOver: (e: React.DragEvent) => e.dataTransfer.types.includes('Files') && e.preventDefault(),
  onDrop: (e: React.DragEvent) => {
    if (!e.dataTransfer.files.length) return
    e.preventDefault()
    add(e.dataTransfer.files)
  },
  onPaste: (e: React.ClipboardEvent) => {
    // A picture or a file that was copied. Copied text often brings a picture of itself, which is not meant.
    if (!e.clipboardData.files.length || e.clipboardData.types.includes('text/plain')) return
    e.preventDefault()
    add(e.clipboardData.files)
  },
})

/** How the chosen files are doing, each with a way to take it out or to try again. It scrolls by itself unless it is in a dialog, which does. */
export function AttachList({ files, inDialog }: { files: Attachments; inDialog?: boolean }) {
  const box = React.useRef<HTMLDivElement>(null)
  const failed = files.items.filter((i) => i.status === 'failed').map((i) => i.id).join()
  // The first that failed comes into view. Again when the others have arrived:
  // their rows get lower then.
  React.useEffect(() => {
    if (failed) box.current?.querySelector('li:has([role=alert])')?.scrollIntoView({ block: 'nearest' })
  }, [failed, files.busy])
  if (!files.items.length) return null
  return (
    <div ref={box} className={inDialog ? 'grid grid-cols-1' : 'mx-auto mb-2 grid max-h-36 max-w-3xl grid-cols-1 overflow-y-auto low:max-h-12'}>
      {/* The list of the library's drop zone, without the zone: the box below takes dropped files itself. */}
      <FileDropzone uploads={files} onFiles={files.add} className="[&>[role=group]]:hidden" />
    </div>
  )
}

/** What the reader should know about a file besides its size. */
function marks(f: StoredFile) {
  const said = []
  if (!f.checked) said.push('not checked')
  if (f.secrets_removed) said.push(f.secrets_removed === 1 ? '1 credential removed' : `${f.secrets_removed} credentials removed`)
  return said.join(', ')
}

/** What is said instead of the size when the content is not there. */
const absent: Partial<Record<StoredFile['state'], string>> = { removed: 'removed', waiting: 'not fetched yet', refused: 'not taken', failed: 'could not be fetched' }

/** Size of a file, or that it is not there, and its marks. */
export const about = (f: StoredFile, marked?: boolean) => [absent[f.state] ?? formatBytes(f.size), marked && marks(f)].filter(Boolean).join(', ')

/** The most room a small picture takes, in pixels. */
const thumbnail = { width: 240, height: 180 }

/** The least height of a picture's place: what says that it could not be loaded needs that much. */
const lowest = 96

/** How long after a failed try a picture is asked for again. */
const retries = [2_000, 8_000]

/** A small picture, loaded when it comes near what is visible. It keeps its place whatever happens. */
function Picture({ src, file, href, width, height, onOpen }: { src: string; file: StoredFile; href: string; width: number; height: number; onOpen: () => void }) {
  const [{ load, failures, broken }, set] = React.useState({ load: 0, failures: 0, broken: false })
  const wait = retries[failures]
  // "Try again" goes away when it is pressed. Without the focus the next keys
  // would act as shortcuts, so it goes to what took the button's place.
  const pressed = React.useRef(false)
  const button = React.useRef<HTMLButtonElement>(null)
  const gaveUp = broken && !wait
  // A low picture, down to a single pixel, gets a place that the notice of a
  // failure fits in, so that nothing moves when it fails.
  const low = height < lowest
  const place = low ? { width: thumbnail.width, minHeight: lowest } : { minWidth: width, minHeight: height }
  React.useLayoutEffect(() => {
    if (pressed.current && document.activeElement === document.body) button.current?.focus({ preventScroll: true })
  }, [gaveUp])
  React.useEffect(() => {
    if (!broken || !wait) return
    const timer = window.setTimeout(() => set((s) => ({ load: s.load + 1, failures: s.failures + 1, broken: false })), wait)
    return () => window.clearTimeout(timer)
  }, [broken, wait])
  if (gaveUp)
    return (
      <div className="grid max-w-full content-center justify-items-start gap-1 rounded-md border border-subtle p-2" style={place}>
        <Text size="meta" tone="secondary" className="flex items-center gap-1 break-words">
          <ImageOff className="size-4 shrink-0" aria-hidden="true" /> {short(file.name)} could not be loaded.
        </Text>
        <div className="flex flex-wrap gap-2">
          <Button
            ref={button}
            size="sm"
            onClick={() => {
              pressed.current = true
              set({ load: load + 1, failures: 0, broken: false })
            }}
          >
            <RotateCw aria-hidden="true" /> Try again
          </Button>
          <Button asChild size="sm">
            <a href={href} download={file.name}>
              <Download aria-hidden="true" /> Download
            </a>
          </Button>
        </div>
      </div>
    )
  return (
    <button ref={button} type="button" aria-label={`Show ${file.name}`} onClick={onOpen} style={low ? place : undefined} className="grid max-w-full cursor-zoom-in content-center justify-items-center overflow-hidden rounded-md border border-subtle">
      {/* Another address each time: a browser may remember that one failed. */}
      <img src={load ? `${src}&try=${load}` : src} alt={file.name} loading="lazy" width={width} height={height} className="h-auto max-w-full" onLoad={() => (pressed.current = false)} onError={() => set((s) => ({ ...s, broken: true }))} />
    </button>
  )
}

/**
 * The files of a message or a task: pictures small, everything else by name. `of`
 * is what they belong to in the API; without it only the names are shown.
 * `marked` says which ones were not checked.
 */
export function ShownFiles({ of, files, marked }: { of?: `/${'conversations' | 'tasks'}/${string}`; files: StoredFile[]; marked?: boolean }) {
  const [open, setOpen] = React.useState<StoredFile>()
  const address = (file: string) => client.url(`${of}/files/${encodeURIComponent(file)}`)
  const pictures = files.filter((f) => of && f.kind === 'image' && f.state === 'stored')
  const rest = files.filter((f) => !pictures.includes(f))
  if (!files.length) return null
  return (
    <div className="mt-2 grid gap-2">
      {!!pictures.length && (
        <ul aria-label="Pictures" className="flex flex-wrap gap-2">
          {pictures.map((f) => {
            const scale = Math.min(1, thumbnail.width / f.width, thumbnail.height / f.height)
            return (
              <li key={f.id} className="max-w-full">
                <Picture src={`${address(f.id)}?preview=true`} file={f} href={address(f.id)} width={Math.max(1, Math.round(f.width * scale))} height={Math.max(1, Math.round(f.height * scale))} onOpen={() => setOpen(f)} />
                {marked && marks(f) && (
                  <Text size="meta" tone="secondary" className="mt-0.5">
                    {marks(f)}
                  </Text>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {!!rest.length && (
        <ul aria-label="Files" className="grid gap-1">
          {rest.map((f) => (
            <li key={f.id} className="flex min-w-0 items-center gap-2">
              <FileIcon className="size-4 shrink-0 text-muted" aria-hidden="true" />
              {of && f.state === 'stored' ? (
                <a href={address(f.id)} download={f.name} className="min-w-0 py-1 break-all text-accent-fg underline">
                  {f.name}
                </a>
              ) : (
                <span className="min-w-0 break-all">{f.name}</span>
              )}
              <Text as="span" size="meta" tone="secondary" className="shrink-0">
                {about(f, marked)}
              </Text>
            </li>
          ))}
        </ul>
      )}
      <Dialog open={!!open} onOpenChange={(o) => !o && setOpen(undefined)}>
        {open && (
          <Dialog.Content
            size="xl"
            title={<span className="break-all">{open.name}</span>}
            description={`${open.width} × ${open.height} pixels, ${formatBytes(open.size)}`}
            footer={
              <Button asChild>
                <a href={address(open.id)} download={open.name}>
                  <Download aria-hidden="true" /> Download
                </a>
              </Button>
            }
          >
            <img src={`${address(open.id)}?preview=true`} alt={open.name} className="mx-auto max-h-[60vh] max-w-full object-contain" />
          </Dialog.Content>
        )}
      </Dialog>
    </div>
  )
}
