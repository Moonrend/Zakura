"use client";
import { useEffect, useState } from "react";
import { apiUrl, getSession } from "@/lib/api";
import Lightbox from "yet-another-react-lightbox";
import Zoom from "yet-another-react-lightbox/plugins/zoom";
import "yet-another-react-lightbox/styles.css";
import { Download, FileText } from "lucide-react";
import { toast } from "sonner";

export function BotFile({agentId,file}: {agentId:string;file:{id:string;name:string;mime?:string;size?:number}}) {
  const [preview,setPreview] = useState("");
  const [open,setOpen] = useState(false);
  const url = `/api/zakurabot/agents/${encodeURIComponent(agentId)}/files/${encodeURIComponent(file.id)}`;
  async function load(url:string,signal?:AbortSignal) {
    const token = getSession();
    const response = await fetch(apiUrl(url),{headers:token ? {Authorization:`Bearer ${token}`} : {},signal});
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
  if (!preview) return <button type="button" onClick={download} aria-label={`下载 ${file.name}`} className="flex w-64 max-w-full items-center gap-3 rounded-2xl border bg-muted px-4 py-3 text-left hover:bg-accent">
    <FileText aria-hidden className="size-7 shrink-0 text-muted-foreground"/>
    <span className="min-w-0 flex-1"><span className="block break-words text-sm font-medium">{file.name}</span><small className="text-muted-foreground">{file.size == null ? "文件" : file.size < 1024 ? `${file.size} B` : `${Math.ceil(file.size/1024)} KiB`}</small></span><Download aria-hidden size={16}/>
  </button>;
  return <><button type="button" aria-label={`查看大图 ${file.name}`} onClick={() => setOpen(true)} className="block max-w-full cursor-zoom-in overflow-hidden rounded-2xl">
    <img draggable={false} src={preview} alt={file.name} className="block h-auto max-h-64 max-w-full object-contain"/>
  </button><Lightbox open={open} close={() => setOpen(false)} slides={[{src:preview,alt:file.name}]} plugins={[Zoom]} carousel={{finite:true}} render={{buttonPrev:()=>null,buttonNext:()=>null}} labels={{Close:"关闭大图","Zoom in":"放大","Zoom out":"缩小"}} toolbar={{buttons:[<button key="download" type="button" className="yarl__button" onClick={download} aria-label="下载原图"><Download/></button>,"zoom","close"]}}/></>;
}
