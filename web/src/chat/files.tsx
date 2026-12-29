import * as React from 'react'
import { Button, Dialog, Text, formatBytes } from '@aurimasniekis/ts-x-ui'
import { FileDropzone, FileInput, useFileUpload } from '@aurimasniekis/ts-x-ui/inputs'
import { useQuery } from '@tanstack/react-query'
import { Download, File as FileIcon } from 'lucide-react'
import { api, client, type Schemas } from '@/api'

type StoredFile = Schemas['FilesFile']

/** The files that go with the next message. They are uploaded as they are added. */
export function useAttachments() {
  const limits = useQuery({ queryKey: ['file-limits'], queryFn: ({ signal }) => api.get('/files/limits', { signal }) }).data
  const uploads = useFileUpload<StoredFile>({ path: '/files', field: 'file', multiple: true, concurrency: 2, maxSize: limits?.file_bytes })
  const { items } = uploads
  const most = limits?.message_files
  const problem = most && items.length > most ? `A message may have at most ${most} files. Remove some.` : items.some((i) => i.status === 'failed') ? 'A file was not uploaded. Try it again or remove it.' : undefined
  return {
    ...uploads,
    problem,
    /** Every file has arrived, so the message can be sent. */
    ready: !problem && items.every((i) => i.status === 'done'),
    ids: items.flatMap((i) => (i.result ? [i.result.id] : [])),
    /** Takes out the files that were sent. What was added meanwhile stays. */
    sent: (ids: string[]) => items.filter((i) => i.result && ids.includes(i.result.id)).forEach((i) => uploads.remove(i.id)),
  }
}

export type Attachments = ReturnType<typeof useAttachments>

/** The button that chooses files. On a phone it offers the camera and the pictures. */
export function AttachButton({ files, disabled }: { files: Attachments; disabled?: boolean }) {
  return (
    <FileInput multiple disabled={disabled} onFiles={files.add} aria-label="Add files" className="shrink-0 gap-0 px-2">
      <span className="sr-only">Add files</span>
    </FileInput>
  )
}

/** How the chosen files are doing, each with a way to take it out or to try again. */
export function AttachList({ files }: { files: Attachments }) {
  if (!files.items.length) return null
  return (
    <div className="mx-auto mb-2 grid max-h-36 max-w-3xl grid-cols-1 gap-2 overflow-y-auto">
      {/* The list of the library's drop zone, without the zone: the box below takes dropped files itself. */}
      <FileDropzone uploads={files} onFiles={files.add} className="[&>[role=group]]:hidden" />
      {files.problem && (
        <Text size="meta" tone="secondary" role="status">
          {files.problem}
        </Text>
      )}
    </div>
  )
}

const address = (conversation: string, file: string) => client.url(`/conversations/${encodeURIComponent(conversation)}/files/${encodeURIComponent(file)}`)

/** The most room a small picture takes, in pixels. */
const thumbnail = { width: 240, height: 180 }

/** The files of one message: pictures small, everything else by name. Without links only the names are shown. */
export function MessageFiles({ conversation, files, links }: { conversation: string; files: StoredFile[]; links: boolean }) {
  const [open, setOpen] = React.useState<StoredFile>()
  const pictures = files.filter((f) => links && f.kind === 'image' && f.state === 'stored')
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
                <button type="button" aria-label={`Show ${f.name}`} onClick={() => setOpen(f)} className="block max-w-full cursor-zoom-in overflow-hidden rounded-md border border-subtle">
                  <img src={`${address(conversation, f.id)}?preview=true`} alt={f.name} width={Math.max(1, Math.round(f.width * scale))} height={Math.max(1, Math.round(f.height * scale))} className="h-auto max-w-full" />
                </button>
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
              {links && f.state === 'stored' ? (
                <a href={address(conversation, f.id)} download={f.name} className="min-w-0 py-1 break-all text-accent-fg underline">
                  {f.name}
                </a>
              ) : (
                <span className="min-w-0 break-all">{f.name}</span>
              )}
              <Text as="span" size="meta" tone="secondary" className="shrink-0">
                {f.state === 'removed' ? 'removed' : formatBytes(f.size)}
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
                <a href={address(conversation, open.id)} download={open.name}>
                  <Download aria-hidden="true" /> Download
                </a>
              </Button>
            }
          >
            <img src={`${address(conversation, open.id)}?preview=true`} alt={open.name} className="mx-auto max-h-[60vh] max-w-full object-contain" />
          </Dialog.Content>
        )}
      </Dialog>
    </div>
  )
}
