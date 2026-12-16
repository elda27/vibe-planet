import { Task } from '../api/client';

export interface ParentIssueGroup {
  key: string;
  isStandalone: boolean;
  title: string;
  issueNumber?: number;
  issueUrl?: string;
  githubRepo?: string;
  parentTask?: Task;
  children: Task[];
  totalCount: number;
  doneCount: number;
  progressPercent: number;
  countsByStatus: Record<string, number>;
}

function emptyCounts(): Record<string, number> {
  return {
    backlog: 0,
    todo: 0,
    in_progress: 0,
    needs_attention: 0,
    in_review: 0,
    done: 0,
    cancelled: 0,
  };
}

function githubParentKey(repo: string | undefined, num: number): string {
  return `gh:${(repo || '').trim().toLowerCase()}#${num}`;
}

export function groupTasksByParent(filteredTasks: Task[], allTasks: Task[]): ParentIssueGroup[] {
  const byId = new Map<string, Task>();
  const byGitHubKey = new Map<string, Task>();
  for (const t of allTasks) {
    byId.set(t.id, t);
    if ((t.github_issue_number || 0) > 0) {
      byGitHubKey.set(githubParentKey(t.github_repo, t.github_issue_number!), t);
    }
  }

  // First determine which tasks are referenced as parents by at least one visible (or existing) child
  const referencedParentKeys = new Map<string, { parentTask?: Task; title: string; issueNumber?: number; issueUrl?: string; githubRepo?: string }>();
  const childAssignments = new Map<string, string>(); // childTaskId -> groupKey

  for (const t of filteredTasks) {
    if ((t.parent_issue_number || 0) > 0) {
      const key = githubParentKey(t.github_repo, t.parent_issue_number!);
      const parentTask = byGitHubKey.get(key);
      childAssignments.set(t.id, key);
      if (!referencedParentKeys.has(key)) {
        referencedParentKeys.set(key, {
          parentTask,
          title: t.parent_issue_title || parentTask?.title || `Issue #${t.parent_issue_number}`,
          issueNumber: t.parent_issue_number,
          issueUrl: t.parent_issue_url || parentTask?.github_issue_url,
          githubRepo: t.github_repo || parentTask?.github_repo,
        });
      }
    } else if (t.parent_task_id) {
      const parentTask = byId.get(t.parent_task_id);
      const key =
        parentTask && (parentTask.github_issue_number || 0) > 0
          ? githubParentKey(parentTask.github_repo, parentTask.github_issue_number!)
          : `task:${t.parent_task_id}`;
      childAssignments.set(t.id, key);
      if (!referencedParentKeys.has(key)) {
        referencedParentKeys.set(key, {
          parentTask,
          title: parentTask?.title || '親タスク',
          issueNumber: parentTask?.github_issue_number || undefined,
          issueUrl: parentTask?.github_issue_url || undefined,
          githubRepo: parentTask?.github_repo || undefined,
        });
      }
    }
  }

  const parentAnchorTaskIds = new Set<string>();
  for (const meta of referencedParentKeys.values()) {
    if (meta.parentTask) {
      parentAnchorTaskIds.add(meta.parentTask.id);
    }
  }

  const groupMap = new Map<string, ParentIssueGroup>();
  for (const [key, meta] of referencedParentKeys.entries()) {
    groupMap.set(key, {
      key,
      isStandalone: false,
      title: meta.title,
      issueNumber: meta.issueNumber,
      issueUrl: meta.issueUrl,
      githubRepo: meta.githubRepo,
      parentTask: meta.parentTask,
      children: [],
      totalCount: 0,
      doneCount: 0,
      progressPercent: 0,
      countsByStatus: emptyCounts(),
    });
  }

  const standaloneChildren: Task[] = [];

  for (const t of filteredTasks) {
    const assignedKey = childAssignments.get(t.id);
    if (assignedKey) {
      const g = groupMap.get(assignedKey)!;
      g.children.push(t);
      continue;
    }
    // If this task is itself the parent header of a visible group, do not duplicate it as standalone
    if (parentAnchorTaskIds.has(t.id)) {
      continue;
    }
    standaloneChildren.push(t);
  }

  const groups: ParentIssueGroup[] = [];
  for (const g of groupMap.values()) {
    finalizeGroupMetrics(g);
    groups.push(g);
  }

  // Sort parent groups by issue number (ascending), then title
  groups.sort((a, b) => {
    if (a.issueNumber && b.issueNumber && a.issueNumber !== b.issueNumber) {
      return a.issueNumber - b.issueNumber;
    }
    return a.title.localeCompare(b.title);
  });

  if (standaloneChildren.length > 0) {
    const standalone: ParentIssueGroup = {
      key: 'standalone',
      isStandalone: true,
      title: '親Issueなし (Standalone)',
      children: standaloneChildren,
      totalCount: 0,
      doneCount: 0,
      progressPercent: 0,
      countsByStatus: emptyCounts(),
    };
    finalizeGroupMetrics(standalone);
    groups.push(standalone);
  }

  return groups;
}

function finalizeGroupMetrics(g: ParentIssueGroup) {
  const counts = emptyCounts();
  for (const t of g.children) {
    counts[t.status] = (counts[t.status] || 0) + 1;
  }
  g.countsByStatus = counts;
  g.totalCount = g.children.length;
  g.doneCount = (counts.done || 0) + (counts.completed || 0) + (counts.resolved || 0);
  g.progressPercent = g.totalCount > 0 ? Math.round((g.doneCount / g.totalCount) * 100) : 0;
}
