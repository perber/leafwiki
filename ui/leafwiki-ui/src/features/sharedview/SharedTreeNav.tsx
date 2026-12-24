import type { SharedTreeNode } from '@/lib/api/shared'
import clsx from 'clsx'
import { ChevronUp } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { sharedPagePath } from './sharedPagePath'

type Props = {
  token: string
  tree: SharedTreeNode
  currentId: string
}

// The navigation of a subtree share link: the pages of the link's tree, the
// way to the current page expanded. It is separate from the wiki's TreeView,
// which is tied to the tree store, editing and drag and drop, and shares only
// its look. Entries show titles; the token and IDs stay in the URLs (#1252).
export default function SharedTreeNav({ token, tree, currentId }: Props) {
  const { t } = useTranslation('sharedView')
  const [expanded, setExpanded] = useState(() => wayTo(tree, currentId))
  const [shownId, setShownId] = useState(currentId)
  if (shownId !== currentId) {
    setShownId(currentId)
    setExpanded((prev) => new Set([...prev, ...wayTo(tree, currentId)]))
  }

  const toggle = (id: string) =>
    setExpanded((prev) => {
      const next = new Set(prev)
      if (!next.delete(id)) next.add(id)
      return next
    })

  return (
    <nav aria-label={t('nav.label')}>
      <ul>
        <SharedTreeItem
          node={tree}
          path={sharedPagePath(token)}
          token={token}
          currentId={currentId}
          expanded={expanded}
          onToggle={toggle}
        />
      </ul>
    </nav>
  )
}

type ItemProps = Omit<Props, 'tree'> & {
  node: SharedTreeNode
  path: string
  expanded: Set<string>
  onToggle: (id: string) => void
}

function SharedTreeItem({ node, path, ...rest }: ItemProps) {
  const { token, currentId, expanded, onToggle } = rest
  const { t } = useTranslation('sharedView')
  const title = node.title || t('nav.untitled')
  const isCurrent = node.id === currentId
  const hasChildren = node.children.length > 0
  const open = hasChildren && expanded.has(node.id)

  return (
    <li>
      <div
        className={clsx(
          'tree-node',
          isCurrent ? 'tree-node--active' : 'tree-node--inactive',
        )}
        style={{ paddingLeft: 4 }}
      >
        <div
          className={clsx('tree-node__marker', {
            'tree-node__marker--active': isCurrent,
          })}
          style={{ left: 8 }}
        />
        <div className="tree-node__main">
          {hasChildren ? (
            <button
              type="button"
              className="flex"
              aria-expanded={open}
              aria-label={t(open ? 'nav.collapse' : 'nav.expand', { title })}
              onClick={() => onToggle(node.id)}
            >
              <ChevronUp
                size={16}
                className={clsx(
                  'tree-node__toggle',
                  open
                    ? 'tree-node__toggle--open'
                    : 'tree-node__toggle--closed',
                )}
              />
            </button>
          ) : (
            <div className="tree-node__toggle-spacer" />
          )}
          <Link
            to={path}
            className="tree-node__link"
            aria-current={isCurrent ? 'page' : undefined}
          >
            <span
              className={clsx('tree-node__title', {
                'tree-node__title--active': isCurrent,
              })}
            >
              {title}
            </span>
          </Link>
        </div>
      </div>
      {open && (
        <ul className="tree-node__children">
          {node.children.map((child) => (
            <SharedTreeItem
              key={child.id}
              node={child}
              path={sharedPagePath(token, child.id)}
              {...rest}
            />
          ))}
        </ul>
      )}
    </li>
  )
}

// The IDs from the top of the tree down to id, both included; the top alone
// if id is not in the tree.
function wayTo(tree: SharedTreeNode, id: string): Set<string> {
  const find = (node: SharedTreeNode): string[] | null => {
    if (node.id === id) return [node.id]
    for (const child of node.children) {
      const below = find(child)
      if (below) return [node.id, ...below]
    }
    return null
  }
  return new Set(find(tree) ?? [tree.id])
}
