import { cn } from "@/lib/utils"

function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="skeleton"
      className={cn(
        "wait-reveal rounded-[4px] bg-hover",
        className,
      )}
      {...props}
    />
  )
}

export { Skeleton }
