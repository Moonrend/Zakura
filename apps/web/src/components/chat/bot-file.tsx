"use client";
import { useEffect, useState } from "react";
import { getSession } from "@/lib/api";
import { Dialog, DialogContent, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Download } from "lucide-react";
import { toast } from "sonner";

export function BotFile({agentId,file}: {agentId:string;file:{id:string;name:string;mime?:string}}) {
  const [preview,setPreview] = useState("");
  const [zoomed,setZoomed] = useState(false);
  const url = `/api/zakurabot/agents/${encodeURIComponent(agentId)}/files/${encodeURIComponent(file.id)}`;
  async function load(url:string,signal?:AbortSignal) {
    const token = getSession();
    const response = await fetch(url,{headers:token ? {Authorization:`Bearer ${token}`} : {},signal});
    if (!response.ok) throw new Error("附件下载失败");
    return URL.createObjectURL(await response.blob());
  }
  useEffect(() => {
    setPreview("");
    if (!file.mime?.startsWith("image/")) return;
    const controller = new AbortController(); let objectUrl = "";
    void load(url,controller.signal).then(value => { if(controller.signal.aborted) URL.revokeObjectURL(value); else {objectUrl=value;setPreview(value);} }).catch(() => {});
    return () => { controller.abort(); if(objectUrl) URL.revokeObjectURL(objectUrl); };
  },[url,file.mime]);
  async function download() {
    try {
      const href = preview || await load(url);
      const link = document.createElement("a");
      link.href = href; link.download = file.name; link.click();
      if (!preview) window.setTimeout(() => URL.revokeObjectURL(href), 1000);
    } catch { toast.error("附件下载失败"); }
  }
  if (!preview) return <Button type="button" variant="secondary" className="max-w-full select-none" onClick={download}><Download/><span className="truncate">{file.name}</span></Button>;
  return <Dialog onOpenChange={() => setZoomed(false)}>
    <DialogTrigger aria-label={`查看大图 ${file.name}`} className="block w-fit max-w-full cursor-zoom-in select-none overflow-hidden rounded-2xl">
      <img draggable={false} src={preview} alt={file.name} className="block h-auto max-h-64 w-auto max-w-[min(100%,20rem)] object-contain" />
    </DialogTrigger>
    <DialogContent className="max-h-[95dvh] w-fit max-w-[96vw] gap-2 bg-neutral-950 p-3 text-white sm:max-w-[96vw]">
      <DialogTitle className="max-w-full truncate pr-10">{file.name}</DialogTitle>
      <div className="min-w-0 overflow-auto"><button type="button" aria-label={zoomed ? "适应窗口" : "查看原始尺寸"} aria-pressed={zoomed} onClick={() => setZoomed(!zoomed)} className={zoomed ? "block cursor-zoom-out" : "block max-w-full cursor-zoom-in"}><img draggable={false} src={preview} alt={file.name} className={zoomed ? "block max-w-none" : "block max-h-[76dvh] max-w-full object-contain"} /></button></div>
      <Button type="button" variant="ghost" className="justify-self-end" onClick={download}><Download/>下载原图</Button>
    </DialogContent>
  </Dialog>;
}
