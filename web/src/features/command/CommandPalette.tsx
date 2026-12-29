import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { api, type Project } from "../../app/api";
import { isApplePlatform } from "../../app/desktop";
import { t as tr, useI18n } from "../../i18n";
import type { Item } from "../workspace/Workspace";
import "./command-palette.css";

export interface CommandPaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  projects: Project[];
  currentProject?: Project;
  onCreateTask?: (projectId: string) => void;
}

type PaletteEntry = {
  id: string;
  group: "search" | "create" | "navigation" | "projects";
  title: string;
  subtitle?: string;
  badge?: string;
  shortcut?: string;
  keywords?: string;
  run: () => void;
};

const TYPE_LABELS: Record<string, string> = {
  projects: "项目",
  tasks: "任务",
  pages: "笔记",
  events: "日程",
};

function matchesQuery(entry: { title: string; subtitle?: string; keywords?: string }, query: string): boolean {
  if (!query) return true;
  const hay = `${entry.title} ${entry.subtitle ?? ""} ${entry.keywords ?? ""}`.toLowerCase();
  return hay.includes(query);
}

export function CommandPalette({
  open,
  onOpenChange,
  projects,
  currentProject,
  onCreateTask,
}: CommandPaletteProps) {
  useI18n();
  const nav = useNavigate();
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [searchResults, setSearchResults] = useState<Item[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const isApple = isApplePlatform();

  // Global keyboard shortcuts: Cmd/Ctrl+K toggles palette; Cmd/Ctrl+, opens Settings.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey) {
        const key = event.key.toLowerCase();
        if (key === "k") {
          event.preventDefault();
          onOpenChange(!open);
          return;
        }
        if (event.key === ",") {
          event.preventDefault();
          if (open) onOpenChange(false);
          nav("/settings");
          return;
        }
      }
      if (open && event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        onOpenChange(false);
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [open, onOpenChange, nav]);

  // Reset state and focus input when opened/closed.
  useEffect(() => {
    if (open) {
      setActiveIndex(0);
      queueMicrotask(() => inputRef.current?.focus());
    } else {
      setQuery("");
      setDebouncedQuery("");
      setSearchResults([]);
      setSearching(false);
      setSearchError(false);
    }
  }, [open]);

  // Debounce search query.
  useEffect(() => {
    if (!open) return;
    const trimmed = query.trim();
    if (!trimmed) {
      setDebouncedQuery("");
      setSearchResults([]);
      setSearching(false);
      setSearchError(false);
      return;
    }
    setSearching(true);
    setSearchError(false);
    const timer = window.setTimeout(() => {
      setDebouncedQuery(trimmed);
    }, 200);
    return () => window.clearTimeout(timer);
  }, [open, query]);

  // Fetch debounced live search results.
  useEffect(() => {
    if (!open || !debouncedQuery) return;
    let cancelled = false;
    setSearching(true);
    setSearchError(false);
    void api<{ items: Item[]; total: number }>(
      `/search?q=${encodeURIComponent(debouncedQuery)}&limit=12`,
    )
      .then((res) => {
        if (cancelled) return;
        setSearchResults(Array.isArray(res?.items) ? res.items : []);
        setSearching(false);
      })
      .catch(() => {
        if (cancelled) return;
        setSearchResults([]);
        setSearchError(true);
        setSearching(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, debouncedQuery]);

  const targetProject = useMemo(() => {
    if (currentProject && !currentProject.archived_at) return currentProject;
    return projects.find((p) => !p.archived_at);
  }, [currentProject, projects]);

  const entries = useMemo<PaletteEntry[]>(() => {
    const q = query.trim().toLowerCase();
    const closeAnd = (fn: () => void) => () => {
      onOpenChange(false);
      fn();
    };

    const searchEntries: PaletteEntry[] = q
      ? searchResults.map((item) => ({
          id: `search:${item.type}:${item.id}`,
          group: "search",
          title: item.title,
          subtitle: item.type === "projects" ? undefined : item.project_title,
          badge: tr(TYPE_LABELS[item.type] ?? item.type),
          run: closeAnd(() => {
            const dest =
              "/projects/" +
              item.project_id +
              (item.type === "projects" ? "" : "/" + item.type + "/" + item.id);
            nav(dest);
          }),
        }))
      : [];

    const createEntries: PaletteEntry[] = targetProject
      ? [
          {
            id: `create:task:${targetProject.id}`,
            group: "create" as const,
            title: tr("新建任务"),
            subtitle: targetProject.title,
            badge: tr("创建"),
            keywords: "new task create add 新建任务 添加任务",
            run: closeAnd(() => {
              if (onCreateTask) onCreateTask(targetProject.id);
              else nav(`/projects/${targetProject.id}/tasks?create=1`);
            }),
          },
          {
            id: `create:page:${targetProject.id}`,
            group: "create" as const,
            title: tr("新建笔记"),
            subtitle: targetProject.title,
            badge: tr("创建"),
            keywords: "new note page create 新建笔记 创建笔记",
            run: closeAnd(() => nav(`/projects/${targetProject.id}/pages?create=1`)),
          },
          {
            id: `create:event:${targetProject.id}`,
            group: "create" as const,
            title: tr("新建日程"),
            subtitle: targetProject.title,
            badge: tr("创建"),
            keywords: "new event schedule calendar create 新建日程 创建日程",
            run: closeAnd(() => nav(`/projects/${targetProject.id}/events?create=1`)),
          },
        ].filter((entry) => matchesQuery(entry, q))
      : [];

    const navEntries: PaletteEntry[] = [
      {
        id: "nav:workspace",
        group: "navigation" as const,
        title: tr("工作台"),
        keywords: "workspace home dashboard 工作台 首页",
        run: closeAnd(() => nav("/")),
      },
      {
        id: "nav:trash",
        group: "navigation" as const,
        title: tr("回收站"),
        keywords: "trash bin deleted 回收站",
        run: closeAnd(() => nav("/trash")),
      },
      {
        id: "nav:settings",
        group: "navigation" as const,
        title: tr("设置"),
        shortcut: isApple ? "⌘," : "Ctrl+,",
        keywords: "settings preferences config 设置 偏好",
        run: closeAnd(() => nav("/settings")),
      },
    ].filter((entry) => matchesQuery(entry, q));

    const projectEntries: PaletteEntry[] = projects
      .map((project) => ({
        id: `nav:project:${project.id}`,
        group: "projects" as const,
        title: project.title,
        subtitle: project.description || undefined,
        badge: project.archived_at ? tr("已归档") : tr("项目"),
        keywords: `project 项目 ${project.title}`,
        run: closeAnd(() => nav(`/projects/${project.id}`)),
      }))
      .filter((entry) => matchesQuery(entry, q));

    return q
      ? [...searchEntries, ...createEntries, ...navEntries, ...projectEntries]
      : [...createEntries, ...navEntries, ...projectEntries];
  }, [query, searchResults, targetProject, projects, nav, onOpenChange, onCreateTask, isApple]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query, debouncedQuery, searchResults.length]);

  const safeActiveIndex = entries.length > 0 ? Math.min(activeIndex, entries.length - 1) : -1;

  useEffect(() => {
    if (safeActiveIndex >= 0) {
      itemRefs.current[safeActiveIndex]?.scrollIntoView?.({ block: "nearest" });
    }
  }, [safeActiveIndex]);

  if (!open) return null;

  const grouped: Array<{ key: PaletteEntry["group"]; label: string; items: Array<{ entry: PaletteEntry; index: number }> }> = [];
  const groupLabels: Record<PaletteEntry["group"], string> = {
    search: tr("搜索结果"),
    create: tr("快速新建"),
    navigation: tr("快速跳转"),
    projects: tr("项目"),
  };

  entries.forEach((entry, index) => {
    let bucket = grouped.find((g) => g.key === entry.group);
    if (!bucket) {
      bucket = { key: entry.group, label: groupLabels[entry.group], items: [] };
      grouped.push(bucket);
    }
    bucket.items.push({ entry, index });
  });

  const handleInputKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      if (entries.length > 0) {
        setActiveIndex((prev) => (prev + 1) % entries.length);
      }
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      if (entries.length > 0) {
        setActiveIndex((prev) => (prev - 1 + entries.length) % entries.length);
      }
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (safeActiveIndex >= 0 && entries[safeActiveIndex]) {
        entries[safeActiveIndex].run();
      }
    }
  };

  return (
    <div
      className="command-palette-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onOpenChange(false);
        }
      }}
    >
      <div
        className="command-palette-dialog"
        role="dialog"
        aria-modal="true"
        aria-label={tr("命令面板")}
      >
        <div className="command-palette-input-row">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <circle cx="11" cy="11" r="8" />
            <path d="m21 21-4.3-4.3" />
          </svg>
          <input
            ref={inputRef}
            type="text"
            className="command-palette-input"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={handleInputKeyDown}
            placeholder={tr("搜索笔记、任务、日程，或输入命令…")}
            aria-label={tr("搜索内容或执行命令")}
            autoComplete="off"
          />
          <kbd className="command-palette-esc">Esc</kbd>
        </div>

        <div className="command-palette-results" role="listbox" aria-label={tr("命令列表")}>
          {query.trim() && searching && (
            <p className="command-palette-status" role="status">
              {tr("正在搜索…")}
            </p>
          )}
          {query.trim() && searchError && !searching && (
            <p className="command-palette-status" role="status">
              {tr("搜索失败")}
            </p>
          )}
          {grouped.map((group) => (
            <div key={group.key} className="command-palette-group">
              <div className="command-palette-group-title">{group.label}</div>
              {group.items.map(({ entry, index }) => {
                const isActive = index === safeActiveIndex;
                return (
                  <button
                    key={entry.id}
                    ref={(el) => {
                      itemRefs.current[index] = el;
                    }}
                    type="button"
                    role="option"
                    aria-selected={isActive}
                    className={"command-palette-item" + (isActive ? " active" : "")}
                    onMouseEnter={() => setActiveIndex(index)}
                    onClick={() => entry.run()}
                  >
                    <span className="command-palette-item-main">
                      <span className="command-palette-item-title">{entry.title}</span>
                      {entry.subtitle && (
                        <span className="command-palette-item-subtitle">{entry.subtitle}</span>
                      )}
                    </span>
                    <span className="command-palette-item-meta">
                      {entry.badge && (
                        <span className="command-palette-badge">{entry.badge}</span>
                      )}
                      {entry.shortcut && (
                        <kbd className="command-palette-shortcut">{entry.shortcut}</kbd>
                      )}
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
          {!searching && entries.length === 0 && (
            <p className="command-palette-empty">{tr("没有匹配的命令或内容")}</p>
          )}
        </div>

        <div className="command-palette-footer" aria-hidden="true">
          <span><kbd>↑</kbd><kbd>↓</kbd> {tr("选择")}</span>
          <span><kbd>↵</kbd> {tr("打开")}</span>
          <span><kbd>Esc</kbd> {tr("关闭")}</span>
        </div>
      </div>
    </div>
  );
}
