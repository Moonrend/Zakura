import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { cn } from "@/lib/utils";

const colors = ["#ffad12", "#228aff", "#ff7016", "#92aeab", "#b09adb"];
export function BotAvatar({ name, url, color, shape, className }: {name:string;url?:string|null;color?:string|null;shape?:string|null;className?:string}) {
  const index = Array.from(name).reduce((n, ch) => (n * 31 + ch.codePointAt(0)!) >>> 0, 0);
  return <Avatar aria-hidden="true" className={cn("after:hidden", className)}>
    {url && <AvatarImage alt="" src={url}/>}
    <AvatarFallback style={{backgroundColor:color || colors[index % colors.length],clipPath:shape === "hexagon" ? "polygon(50% 0,95% 24%,95% 76%,50% 100%,5% 76%,5% 24%)" : undefined}}>
      <span className="absolute top-[23%] left-[52%] h-[16%] w-[7%] -rotate-[25deg] rounded-full bg-neutral-900"/><span className="absolute top-[20%] left-[73%] h-[16%] w-[7%] -rotate-[25deg] rounded-full bg-neutral-900"/>
    </AvatarFallback>
  </Avatar>;
}
