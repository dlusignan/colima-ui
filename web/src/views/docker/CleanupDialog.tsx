import { useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import { bytesOrUnknown, nothingToClean } from './diskUsageText'

function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'docker_unavailable') return 'Docker is not reachable in this VM yet.'
    if (error.status === 0) return 'Could not reach the server.'
  }
  return 'The preview could not be loaded.'
}

/**
 * Shows what one clean-up would remove, then asks to start it. The preview is
 * read when the dialog opens (the body mounts) and never refetched while it is
 * open; closing drops it, so the next opening reads a fresh one.
 */
export function CleanupDialog({
  profile,
  open,
  onOpenChange,
  onConfirm,
}: {
  profile: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onConfirm: () => void
}) {
  const cancelRef = useRef<HTMLButtonElement>(null)
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent initialFocus={cancelRef}>
        <CleanupBody profile={profile} cancelRef={cancelRef} onClose={() => onOpenChange(false)} onConfirm={onConfirm} />
      </AlertDialogContent>
    </AlertDialog>
  )
}

function CleanupBody({
  profile,
  cancelRef,
  onClose,
  onConfirm,
}: {
  profile: string
  cancelRef: React.RefObject<HTMLButtonElement | null>
  onClose: () => void
  onConfirm: () => void
}) {
  const query = useQuery({
    queryKey: [...queryKeys.usage(profile), 'cleanup-preview'] as const,
    queryFn: ({ signal }) => api.getDockerCleanupPreview(profile, signal),
    gcTime: 0,
    staleTime: Infinity,
    // The section reads the same preview to enable its button; the dialog wants a fresh one each time it opens.
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    retry: false,
  })
  const p = query.data
  const loading = query.isPending || query.isFetching
  const empty = p && !loading ? nothingToClean(p) : false

  let preview
  if (loading) {
    preview = <p className="text-sm text-muted-foreground">Loading the preview…</p>
  } else if (query.isError || !p) {
    preview = (
      <div role="alert" className="flex items-center justify-between gap-2 rounded-lg border border-destructive px-3 py-2 text-sm">
        <span>{errorText(query.error)}</span>
        <Button type="button" variant="outline" size="sm" onClick={() => void query.refetch()}>
          Retry
        </Button>
      </div>
    )
  } else if (empty) {
    preview = <p className="text-sm">Nothing to clean up.</p>
  } else {
    preview = (
      <ul aria-label="What would be removed" className="list-inside list-disc text-sm">
        <li>
          Stopped containers: {p.containers.count}, {bytesOrUnknown(p.containers.bytes)}
        </li>
        <li>Unused networks: {p.networks.count}</li>
        <li>
          Dangling images: {p.images.count}, {bytesOrUnknown(p.images.bytes)}
        </li>
        <li>Build cache: {bytesOrUnknown(p.buildCache.bytes)}</li>
      </ul>
    )
  }

  return (
    <>
      <AlertDialogHeader>
        <AlertDialogTitle>Clean up unused Docker data?</AlertDialogTitle>
        <AlertDialogDescription>
          Removes stopped containers, unused networks, dangling images and the build cache. This cannot be undone.
          Volumes and tagged images are never touched.
        </AlertDialogDescription>
      </AlertDialogHeader>
      {preview}
      {p && !loading && !empty && (
        <p className="text-xs text-muted-foreground">
          A snapshot: the clean-up removes what exists when each step runs. Sizes are upper bounds, because shared layers
          are freed only once.
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel ref={cancelRef}>Cancel</AlertDialogCancel>
        <AlertDialogAction
          variant="destructive"
          disabled={!p || loading || query.isError || empty}
          onClick={() => {
            onClose()
            onConfirm()
          }}
        >
          Clean up
        </AlertDialogAction>
      </AlertDialogFooter>
    </>
  )
}
