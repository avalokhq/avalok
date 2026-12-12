import { Bot, Cloud, FileText, KeyRound, Package, ScrollText, Server } from 'lucide-react'
import { cn } from '../../lib/cn'
import { PROVIDER_IMAGES } from '../../lib/providers'

const GLYPHS: Record<string, React.FC<{ className?: string }>> = {
  file: FileText,
  ssh: KeyRound,
  journald: ScrollText,
  containerd: Package,
  agent: Bot,
  'object-prefix': Cloud,
}

interface Props {
  /** A connection kind (`kubernetes`, `s3`, ...) or source kind (`k8s-workload`, `file`, ...). */
  provider: string
  className?: string
}

/** Brand icon for a connection or source kind. Decorative: pair it with a visible name. */
export default function ProviderIcon({ provider, className }: Props) {
  const img = PROVIDER_IMAGES[provider]
  if (img) return <img src={img.src} alt="" aria-hidden className={cn('size-4 shrink-0', className)} />
  const Icon = GLYPHS[provider] ?? Server
  return <Icon aria-hidden className={cn('size-4 shrink-0 text-fg-muted', className)} />
}
