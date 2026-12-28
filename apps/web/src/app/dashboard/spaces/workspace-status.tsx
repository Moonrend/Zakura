function workspaceStatusView(status: string) {
  switch (status) {
    case "running":
    case "ready":
      return { label: "运行中", dot: "bg-success" };
    case "starting":
    case "provisioning":
      return { label: "启动中", dot: "bg-warning" };
    case "stopping":
      return { label: "停止中", dot: "bg-warning" };
    case "error":
    case "failed":
      return { label: "异常", dot: "bg-destructive" };
    default:
      return { label: "已停止", dot: "bg-muted-foreground" };
  }
}

export function WorkspaceStatus({ status }: { status: string }) {
  const { label, dot } = workspaceStatusView(status);
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
      <span aria-hidden="true" className={`size-1.5 rounded-full ${dot}`} />
      <span><span className="sr-only">工作区</span>{label}</span>
    </span>
  );
}
