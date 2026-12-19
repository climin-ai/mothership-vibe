import type { WorkspaceFileEntry } from '@/lib/api';

/**
 * G5 — turn the flat `api.workspaces.files` list into a collapsible tree.
 */
export interface WorkspaceTreeNode {
  name: string;
  path: string;
  type: 'file' | 'dir';
  children: WorkspaceTreeNode[];
}

function findOrCreateDir(
  children: WorkspaceTreeNode[],
  name: string,
  path: string,
): WorkspaceTreeNode {
  let node = children.find((entry) => entry.type === 'dir' && entry.name === name);
  if (!node) {
    node = { name, path, type: 'dir', children: [] };
    children.push(node);
  }
  return node;
}

function sortTree(nodes: WorkspaceTreeNode[]): void {
  nodes.sort((a, b) => {
    if (a.type !== b.type) return a.type === 'dir' ? -1 : 1;
    return a.name.localeCompare(b.name);
  });
  for (const node of nodes) {
    if (node.children.length > 0) sortTree(node.children);
  }
}

export function buildWorkspaceTree(entries: WorkspaceFileEntry[]): WorkspaceTreeNode[] {
  const roots: WorkspaceTreeNode[] = [];

  for (const entry of entries) {
    const parts = entry.path.split('/').filter(Boolean);
    if (parts.length === 0) continue;

    let children = roots;
    let currentPath = '';

    for (let index = 0; index < parts.length; index += 1) {
      const name = parts[index] as string;
      currentPath = currentPath.length > 0 ? `${currentPath}/${name}` : name;
      const isLast = index === parts.length - 1;

      if (isLast && entry.type === 'file') {
        if (!children.some((node) => node.type === 'file' && node.path === currentPath)) {
          children.push({ name, path: currentPath, type: 'file', children: [] });
        }
      } else {
        const node = findOrCreateDir(children, name, currentPath);
        children = node.children;
      }
    }
  }

  sortTree(roots);
  return roots;
}
