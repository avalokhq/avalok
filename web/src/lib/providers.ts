// Display names and icon assets for connection kinds and source kinds.
import type { ConnectionKind, SourceKind } from './types'

/** Icons that ship as image assets in /public/icons (everything else uses a lucide glyph). */
export const PROVIDER_IMAGES: Record<string, { src: string; alt: string }> = {
  kubernetes: { src: '/icons/kubernetes.svg', alt: 'Kubernetes' },
  'k8s-workload': { src: '/icons/kubernetes.svg', alt: 'Kubernetes' },
  docker: { src: '/icons/docker.svg', alt: 'Docker' },
  s3: { src: '/icons/s3.svg', alt: 'Amazon S3' },
  azureblob: { src: '/icons/azure-blob.svg', alt: 'Azure Blob Storage' },
  azurefile: { src: '/icons/azure-file.svg', alt: 'Azure Files' },
  gcs: { src: '/icons/gcs.svg', alt: 'Google Cloud Storage' },
  winrm: { src: '/icons/winrm.svg', alt: 'WinRM' },
  eventlog: { src: '/icons/windows-eventlog.svg', alt: 'Windows Event Log' },
  iis: { src: '/icons/iis.svg', alt: 'IIS' },
}

const CONNECTION_NAMES: Record<ConnectionKind, string> = {
  kubernetes: 'Kubernetes',
  s3: 'Amazon S3',
  azureblob: 'Azure Blob',
  azurefile: 'Azure Files',
  gcs: 'Google Cloud Storage',
  ssh: 'SSH',
  winrm: 'WinRM',
  agent: 'Agent',
}

const SOURCE_NAMES: Record<SourceKind, string> = {
  'k8s-workload': 'Kubernetes workload',
  'object-prefix': 'Object storage',
  file: 'Log file',
  journald: 'journald',
  docker: 'Docker container',
  containerd: 'containerd',
  iis: 'IIS logs',
  eventlog: 'Windows Event Log',
}

export function connectionKindName(kind: string): string {
  return CONNECTION_NAMES[kind as ConnectionKind] ?? kind
}

export function sourceKindName(kind: string): string {
  return SOURCE_NAMES[kind as SourceKind] ?? kind
}

/** Source kinds whose files can be listed, read, searched and downloaded. */
export const BROWSABLE_KINDS: readonly SourceKind[] = ['object-prefix', 'file', 'iis']

export function isBrowsable(kind: string): boolean {
  return (BROWSABLE_KINDS as readonly string[]).includes(kind)
}
