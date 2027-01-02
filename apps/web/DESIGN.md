# Zakura Web — design contract

Every page in `apps/web` follows this file. When code and this file disagree, this file wins; when this file is silent, follow the nearest page that already follows it.

## Direction

A quiet, monochrome desktop tool: OpenCode's settings, Cursor's restraint, Fluid Functionalism's components. Small type, tight rhythm, hairlines, no decoration. Users should be able to do a job in one obvious place with one click, the way desktop and web software has worked for decades.

- **No cards for page sections.** A page is a header and groups on the canvas. The only boxed surfaces are grouped lists (settings rows, entity lists), tables, and floating layers (menus, popovers, dialogs). Never nest boxes.
- **Black, white and gray.** No colored or tinted backgrounds, gradients, glows, glass or colored status boxes. Color appears only as red error text, and as a small success or warning icon or dot when a state must be scanned.
- **No page motion.** Pages, sections, rows and steps appear in place: no fade-in, slide-up, stagger, or "rise" on content. The only motion is what the FF components do themselves (hover highlight glide, popup/dialog enter, switch thumb). Don't add `animate-*`, `transition-all`, or motion on content.
- **Stable positions.** Content never jumps: titles stay put between steps, inline messages appear below the action that caused them, loading placeholders have the shape of the content.
- **No template chrome.** No ALL-CAPS labels, eyebrows above headings, `01/02/03` markers, stat-card hero rows, icon tiles, emoji, badge spam, "A · B · C" metadata chains, `→` appended to buttons.

## Tokens (globals.css)

| Use | Token / class |
|---|---|
| Page canvas | `bg-background` (#fafafa / #171717) |
| Grouped box fill | `bg-card` (#fff / #1f1f1f) with `border border-border` |
| Floating layer | FF components pick it (Elevated / surfaces) |
| Text | `text-foreground`; secondary `text-muted-foreground`. Two text colors only; never `text-foreground/60`. Errors `text-destructive`. |
| Hover / pressed / selected fill | `bg-hover` / `bg-active` / `bg-selected` (translucent, work on any surface) |
| Hairline | `border-border` |
| Radius | controls 4px (`rounded-[4px]`, `rounded-md`, `rounded-lg` all resolve to 4px), boxes and popups 8px (`rounded-xl`). `rounded-full` only for avatars, dots, switches. |

Fonts are not specified beyond what globals.css already sets. Don't add font families.

### Type

Use the FF roles as Tailwind utilities (tailwind-merge knows them, so `cn("text-caption", "text-muted-foreground")` is safe):

| Role | Class | Use |
|---|---|---|
| Page title | `text-[20px] leading-7 font-medium` (inside `PageHeader`, don't hand-write) | one per page |
| Title | `text-title` (16/22) + `font-medium` | dialog titles (FF Dialog sets it) |
| Subtitle | `text-subtitle` (14/20) + `font-medium` | section titles (inside `SettingsSection`) |
| Body | `text-body` (13/20) | default UI text, row labels (`font-medium`) |
| Caption | `text-caption` (12/16) | descriptions, metadata, help text |
| Micro | `text-micro` (11/14) | counters and key caps only |

Weights: normal for text, `font-medium` for titles, row labels, selected items. Never `font-semibold`/`font-bold`. No `uppercase`, no `tracking-*` on labels. Long-form prose (help text from markdown) goes in `.typeset`.

### Spacing and size

Spacing scale: 2, 4, 6, 8, 10, 12, 16, 20, 24, 32, 40, 48px. Containers set the gap (`flex flex-col gap-*`, `grid gap-*`); new code doesn't put margins on each child. Related things are close (label → field 8px), groups are far (section → section 32px).

Controls are 36px (FF default) or 28px (`size="compact"`) in dense places: table rows, row actions, toolbars, list trailing actions. Never set `h-*` on a Button, Input or Select.

## Components

### Use the official Fluid Functionalism components (`@/components/ui/*`)

Read the component's source before using it: the APIs are not shadcn's. Craft notes: https://github.com/mickadesign/fluid-functionalism/blob/main/skills/fluid-functionalism/references/craft.md

| Need | Component | Notes |
|---|---|---|
| Button | `Button` | `variant`: `primary` (one per view) · `secondary` · `tertiary` · `ghost` · `destructive`. `size`: `default` · `compact` · `icon` · `icon-compact`. `loading` (keeps width, disables). `leadingIcon={Plus}` / `trailingIcon` take a component, not an element. `render={<Link href="…" />}` for navigation. Icon-only buttons need `aria-label` and a `Tooltip`. |
| Text field | `Input`, `Textarea`, `Field` (+ `FieldLabel`, `FieldDescription`, `FieldError`) | no height/radius/text classes |
| Select | `Select` + `SelectTrigger placeholder` + `SelectContent` + `SelectItem index={i} value=…` | every item needs its `index`; `onValueChange(value: string)` |
| Switch | `Switch label="…" checked onToggle={() => …}` | `onToggle` takes no argument. In a `SettingsRow` add `className={switchLabelHidden}` (from settings-shell). |
| Checkbox | `Checkbox checked onCheckedChange` | |
| Radio | `RadioGroup` + `RadioItem` | read the source |
| Tabs | `Tabs selectedIndex onSelect` + `TabsItem` + `TabsPanel` | only for switching views of the same object; never as page navigation |
| Menu | `DropdownMenu` + `DropdownTrigger` + `DropdownContent` + `MenuItem label index onSelect destructive` (from `@/components/ui/dropdown` and `@/components/ui/menu-item`) | the ⋯ menu for secondary row actions |
| Dialog | `Dialog` + `DialogContent size="sm" \| "lg" \| "xl"` + `DialogHeader/Title/Description/Footer` | sm 400px is the default |
| Tooltip | `<Tooltip content="…"><Button …/></Tooltip>`, `TooltipGroup` for a row of icon buttons | |
| Table | `Table`, `TableHeader`, `TableBody`, `TableRow`, `TableHead`, `TableCell`, `TableEmpty` | for data with 3+ comparable columns |
| Badge | `Badge variant="ghost"` | sparingly; status is usually plain text |
| Copyable value | `InputCopy`, `CodeBlock` | commands, tokens, URLs |
| Collapsible section | `Accordion` | for "高级" options |
| Search/pick from many | `Combobox` | |
| Breadcrumb | `Breadcrumb` | pages 2+ levels deep |

Don't use `Card` (page sections are not cards) or `Banner` with a colored status.

### Project layout pieces (`@/components/settings-shell`)

| Piece | What it is |
|---|---|
| `PageShell width="narrow" \| "default" \| "wide"` | The page column, sections 32px apart. Settings pages are `narrow` (720px); lists and tables `default`. |
| `PageHeader title description actions back` | Page title, an optional one-line description, the page's actions (one `primary` at most), optional back link for detail pages. `SettingsHeader` is the same thing. |
| `SettingsSection title description action plain` | A titled group. Children are `SettingsRow`s inside one hairline box with hairline dividers. `plain` drops the box for a table or `ListGroup`. |
| `SettingsRow label description htmlFor stacked` | Name + 12px explanation on the left, the control on the right. `stacked` for wide controls (textarea, code). |
| `SettingsFooter` | Section-level buttons (保存) at the end of a section. |
| `ListGroup` + `ListRow title description leading meta actions href onClick` | Entity lists (devices, agents, keys, spaces). The whole row opens the thing (`href` → page, `onClick` → dialog). `meta` is status text inside the row; `actions` are controls beside it (Switch, ⋯ menu). |
| `EmptyState title description action` | Inside the group it would fill. One sentence and one action. |
| `TableGroup` / `tableGroupClass` | The hairline frame around an FF `Table` (scrolls sideways when columns don't fit). |
| `SettingsSaveIndicator` + `useSaveStatus` (`@/hooks/use-save-status`) | Status for settings that save the moment they change: `const save = useSaveStatus(); save.run(() => api(…))`. |
| `SettingsLoadError`, `TableActions` | as named |

shadcn pieces with no FF equivalent stay: `Sheet` (avoid, see below), `Popover`, `Avatar`, `Separator`, `Label`, `Collapsible`, `Skeleton`, toast (`sonner`), `useConfirmDialog`, `PageLoading`.

### Coming from shadcn props

The old shadcn copies are gone; everything uses the FF components above. When porting code or reading old examples:

| shadcn habit | FF |
|---|---|
| `variant="default"` / no variant | `primary` |
| `variant="outline"` / `"secondary"` | `secondary` |
| `variant="link"` | `tertiary`, or a real link |
| `size="sm"` / `"xs"` | `compact` |
| `size="lg"` | `default` |
| `size="icon-sm"` / `"icon-xs"` | `icon-compact` |
| spinner + changed label | `loading` |
| `Switch onCheckedChange={(v) => …}` | `Switch onToggle={() => …(!checked)} label="…"` |
| `Select items=[…]` (Base UI) | `SelectItem index value` children |
| `TabsList/TabsTrigger/TabsContent` | `TabsItem/TabsPanel` with `selectedIndex/onSelect`, or better: no tabs |
| `DialogContent className="sm:max-w-…"` | `DialogContent size` |
| `Card*` | `SettingsSection` / `ListGroup` / nothing |

## Patterns

### App shell

Left sidebar + content. Sub-pages of a section are sidebar items (服务器 → 设备 / 组网 / 公网暴露 / 安全策略 / 自托管服务; 模型 → 模型路由 / 上游供应商). Settings, Space config and the admin console replace the sidebar with their own category list and a 返回 link. Pages never add their own top tab bars for navigation.

Navigation motion, the only motion on navigation: the current-page background glides to the new row (keep every page of one sidebar in one `SidebarMenu`, with group names as plain `role="presentation"` rows, so the glide crosses groups); going into settings, a Space or the admin console pushes the new list in from the right by 16px on `spring.moderate` while the old one leaves, and 返回 slides back (`AppSidebar`). The page content itself appears in place.

### A settings page (OpenCode style)

```
<PageShell width="narrow">
  <PageHeader title="账户" />
  <SettingsSection title="个人资料">
    <SettingsRow label="显示名称" description="团队成员看到的名字。" htmlFor="name"><Input id="name" … /></SettingsRow>
    <SettingsRow label="头像">…</SettingsRow>
  </SettingsSection>
  <SettingsSection title="安全">…</SettingsSection>
</PageShell>
```

- Every setting is a row: name, one short sentence, control. Selects 200–240px wide, switches at the row end.
- Switches and selects save immediately and say so with `SettingsSaveIndicator` in the page header. A group of text fields saves with one `保存` in `SettingsFooter`, enabled only when something changed.
- Related settings live together on one page. Don't scatter one feature's settings over several pages, tabs and dialogs.
- Destructive settings (delete, leave) are the last section, plain buttons with `variant="destructive"` and a confirmation.

### Lists of things

`ListGroup` of `ListRow`s. The row opens the thing. The ⋯ menu (`actions`) holds secondary actions (rename, delete). An empty list shows `EmptyState` with the add action. A list with more than ~8 items gets a search field above it. Tables only for comparing columns (members, audit log, keys).

### Detail and creation

- Opening a thing navigates to its detail page (`PageHeader back`) or opens one dialog. No sheets for details; replace existing `Sheet` details with a page or a dialog.
- Dialogs are for one short task: create, rename, confirm, sign in. One level only: never a dialog that opens another dialog, never a dialog with internal "back" pages. A dialog that grows a second step (e.g. 添加设备 → 安装命令) stays the same dialog and changes its content forward only.
- Dialog footer: `secondary` 取消 then the `primary` verb ("添加设备", "保存", "删除设备" as `destructive`). Enter submits, Esc closes, focus returns to the trigger.
- Confirm only what destroys data or interrupts running work. The confirmation names the consequence in one sentence.

### One click, then progressive disclosure

- A job is one action: "更新" checks, applies every pending update and verifies, behind one confirmation. Never two buttons for two halves of one job, never a separate page for one job's status.
- Show the essential choice first. Put advanced options (custom command, model routing, raw config) behind an `Accordion` labelled 高级, or on the detail page.
- Prepare things automatically when the user has made the choice (download an image when an agent is added), and show progress in place.

### States

- **Loading:** `PageLoading` or skeleton rows (`bg-hover`) shaped like the content; they appear only after 300ms. No spinners for page loads. Buttons use `loading`.
- **Switching what a view shows** (another conversation, another device, another mode): keep the current content on screen, inert, until the next is ready, then swap in one frame. Only a wait longer than 300ms covers it with one skeleton, and a skeleton that appeared stays at least 300ms. Never blank the view first, never let a title or status line disappear and come back. Helpers: `src/components/chat/use-switch-hold.tsx` (`useRevealAfterDelay`, `HeldContent`). Components that remount per item start from their last known data (a small cache) instead of an empty state.
- **Empty:** `EmptyState`.
- **Error:** inline `text-destructive` sentence under the failed action, with 重试 where it helps. Toasts only for results of background work.
- **Success:** the UI changes in place (the row updates). Toast only when the result is otherwise invisible.

### Copy

Chinese, short, plain. Buttons are verbs that say what happens (添加设备, 保存, 删除); the toast uses the same verb (已删除). Descriptions are one sentence that helps decide. No marketing tone, no exclamation marks, no emoji, no jargon where a plain word works.

## Deliberate deviations from Fluid Functionalism

Local edits to installed FF files. Re-apply them after updating a file from the registry:

- `src/lib/shape-context.tsx`: the `rounded` shape is 4px controls / 8px containers (FF: 8 / 12).
- `src/components/ui/dialog.tsx` supports `disablePointerDismissal` for dialogs that hold live work, such as a terminal sign-in. `DialogContent` caps its height to the window and scrolls inside.
- `src/components/ui/dialog.tsx` and `src/lib/popup.ts` share `PopupShieldContainer` so popup shields stay below the options in dialogs with a custom portal container, including MCP installation.
- `src/components/ui/input-copy.tsx`, `src/components/ui/code-block.tsx`: user-facing strings in Chinese (复制 / 已复制 / 复制失败).
- `src/components/ui/scroll-area.tsx`: a vertical-only `ScrollArea` overrides Base UI's inline `min-width: fit-content` on its content, so rows inside truncate at the edge instead of growing to their longest text and being clipped.

Other deviations:

- Page titles are 20px medium, not the 28px bold display role.
- Colors are neutral grays; `--fluid-accent` is the foreground color, so switches and focus are monochrome.

## Working rules for agents

- Shared files belong to the orchestrator: `src/components/ui/**`, `src/lib/{shape,size,surface,icon}-context.tsx`, `src/lib/type-scale.ts`, `src/lib/utils.ts`, `src/app/globals.css`, `src/components/settings-shell.tsx`, `src/components/app-sidebar.tsx`, `src/app/dashboard/layout.tsx`, `src/lib/settings-nav.ts`, this file. Don't edit them; report what you need.
- Keep behavior: API calls, data shapes, permissions and edge cases stay as they are unless the task says otherwise.
- Verify with `./node_modules/.bin/tsc -p tsconfig.json --noEmit` from `apps/web` (other agents edit other areas at the same time; fix only errors in your files) and the `src/lib/*.test.ts` files that cover logic you changed:
  `pnpm --filter @zakura/shared exec tsx --tsconfig ../../apps/web/tsconfig.json --test ../../apps/web/src/lib/<name>.test.ts` from the repo root.
- Don't commit, don't start or stop the dev server, don't run the full test suite.
