import { Link } from 'react-router-dom'
import { buttonClass, type ButtonSize, type ButtonVariant } from './buttonStyles'

interface ButtonLinkProps extends Omit<React.AnchorHTMLAttributes<HTMLAnchorElement>, 'href'> {
  /** In-app route (client-side navigation). */
  to?: string
  /** Plain href: downloads, exports, external docs. Use with `download` for files. */
  href?: string
  variant?: ButtonVariant
  size?: ButtonSize
  leftIcon?: React.ReactNode
  rightIcon?: React.ReactNode
  iconOnly?: boolean
  disabled?: boolean
}

/** A link that looks like a Button. Use for navigation and downloads instead of wrapping a <button> in an <a>. */
export default function ButtonLink({ to, href, variant = 'secondary', size = 'md', leftIcon, rightIcon, iconOnly, disabled, className, children, ...props }: ButtonLinkProps) {
  const cls = buttonClass(variant, size, iconOnly, className)
  const content = <>{leftIcon}{children}{rightIcon}</>
  if (disabled) {
    return <a aria-disabled="true" className={cls} {...props}>{content}</a>
  }
  if (to !== undefined) {
    return <Link to={to} className={cls} {...props}>{content}</Link>
  }
  return <a href={href} className={cls} {...props}>{content}</a>
}
