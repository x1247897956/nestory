import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router-dom";
import { CommandPalette } from "./CommandPalette";
import type { Project } from "../../app/api";

const sampleProjects: Project[] = [
  {
    id: "proj-1",
    title: "Alpha",
    description: "First project",
    archived_at: null,
    version: 1,
    created_at: 1,
    updated_at: 1,
  },
  {
    id: "proj-2",
    title: "Beta",
    description: "Second project",
    archived_at: null,
    version: 1,
    created_at: 2,
    updated_at: 2,
  },
];

function Harness({
  initialPath = "/",
  currentProject,
  onCreateTask,
}: {
  initialPath?: string;
  currentProject?: Project;
  onCreateTask?: (projectId: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const loc = useLocation();
  return (
    <div>
      <div data-testid="location">{loc.pathname + loc.search}</div>
      <button type="button" onClick={() => setOpen(true)}>
        trigger
      </button>
      <CommandPalette
        open={open}
        onOpenChange={setOpen}
        projects={sampleProjects}
        currentProject={currentProject}
        onCreateTask={onCreateTask}
      />
    </div>
  );
}

function mount(props?: { initialPath?: string; currentProject?: Project; onCreateTask?: (id: string) => void }) {
  const router = createMemoryRouter(
    [{ path: "*", element: <Harness {...props} /> }],
    { initialEntries: [props?.initialPath ?? "/"] },
  );
  return render(<RouterProvider router={router} />);
}

beforeEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("opens with Cmd+K and Ctrl+K, closes with Esc, and navigates to /settings with Cmd+,", () => {
  mount();
  expect(screen.queryByRole("dialog", { name: "命令面板" })).not.toBeInTheDocument();

  // Cmd+K opens
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  expect(screen.getByRole("dialog", { name: "命令面板" })).toBeVisible();
  expect(screen.getByRole("dialog", { name: "命令面板" })).toHaveAttribute("aria-modal", "true");

  // Esc closes
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByRole("dialog", { name: "命令面板" })).not.toBeInTheDocument();

  // Ctrl+K opens
  fireEvent.keyDown(window, { key: "k", ctrlKey: true });
  expect(screen.getByRole("dialog", { name: "命令面板" })).toBeVisible();

  // Cmd+, navigates directly to /settings and closes palette
  fireEvent.keyDown(window, { key: ",", metaKey: true });
  expect(screen.queryByRole("dialog", { name: "命令面板" })).not.toBeInTheDocument();
  expect(screen.getByTestId("location")).toHaveTextContent("/settings");
});

it("performs debounced live search via /api/v1/search and supports ArrowDown/ArrowUp + Enter navigation", async () => {
  const fetchMock = vi.fn().mockResolvedValue(
    new Response(
      JSON.stringify({
        items: [
          {
            id: "note-99",
            type: "pages",
            title: "Architecture Spec",
            project_id: "proj-1",
            project_title: "Alpha",
            archived: false,
          },
          {
            id: "task-77",
            type: "tasks",
            title: "Ship Desktop App",
            project_id: "proj-2",
            project_title: "Beta",
            archived: false,
          },
        ],
        total: 2,
      }),
      { status: 200 },
    ),
  );
  vi.stubGlobal("fetch", fetchMock);

  mount();
  fireEvent.keyDown(window, { key: "k", metaKey: true });

  const input = screen.getByLabelText("搜索内容或执行命令");
  fireEvent.change(input, { target: { value: "Desktop" } });

  await waitFor(() =>
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/search?q=Desktop&limit=12",
      expect.objectContaining({ method: "GET" }),
    ),
  );

  await waitFor(() => expect(screen.getByText("Architecture Spec")).toBeVisible());
  expect(screen.getByText("Ship Desktop App")).toBeVisible();

  // First result is active by default; ArrowDown selects second result, Enter navigates to it
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter" });

  expect(screen.queryByRole("dialog", { name: "命令面板" })).not.toBeInTheDocument();
  expect(screen.getByTestId("location")).toHaveTextContent("/projects/proj-2/tasks/task-77");
});

it("supports quick navigation and quick create actions for current project", () => {
  const onCreateTask = vi.fn();
  mount({ currentProject: sampleProjects[1], onCreateTask });

  fireEvent.keyDown(window, { key: "k", metaKey: true });
  fireEvent.click(screen.getByRole("option", { name: /新建任务/ }));
  expect(onCreateTask).toHaveBeenCalledWith("proj-2");

  // Reopen and test quick create note
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  fireEvent.click(screen.getByRole("option", { name: /新建笔记/ }));
  expect(screen.getByTestId("location")).toHaveTextContent("/projects/proj-2/pages?create=1");

  // Reopen and navigate to Trash
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  fireEvent.click(screen.getByRole("option", { name: /回收站/ }));
  expect(screen.getByTestId("location")).toHaveTextContent("/trash");
});
