import React from "react";
import { builtinToolLabel } from "@/lib/builtin-tool-label";

type Fields = Record<string, unknown>;
const object = (value: unknown): Fields => value && typeof value === "object" && !Array.isArray(value) ? value as Fields : {};
const scalar = (value: unknown) => typeof value === "string" || typeof value === "number" ? String(value) : typeof value === "boolean" ? (value ? "是" : "否") : "";
const fields: Record<string,string> = {
  query:"搜索内容", limit:"数量上限", around_seq:"消息位置", source:"来源", kind:"类型", session_id:"会话", title:"标题", question:"问题", name:"名称", path:"路径", id:"编号", target:"目标", agent:"接收 Agent", prompt:"任务", message:"消息", action:"操作", instructions:"说明", schedule:"计划", enabled:"启用", server:"服务", uri:"资源地址", url:"网址", selector:"网页元素", text:"文本", submit:"提交表单", code:"代码", patch:"补丁", timeout_ms:"超时（毫秒）", fileId:"附件编号", offset:"读取位置", computerId:"计算机", nextOffset:"下次读取位置", size:"字节数", eof:"已读至末尾", content:"内容", stdout:"输出", imported:"导入数量", nextRunAt:"下次运行", runId:"运行编号", sessionId:"会话编号", childSessionId:"子会话", response:"回复", status:"状态", schedulePattern:"计划", deleted:"已删除", applied:"已应用", sent:"已发送", messageId:"消息编号", description:"说明", bypassToolApproval:"跳过工具审批", arguments:"调用参数", options:"选项", members:"群聊成员"
};
const roles: Record<string,string> = {user:"用户", assistant:"助手", system:"系统", tool:"工具",user_message:"用户消息",assistant_message:"助手消息",tool_call_start:"开始调用",tool_call_result:"工具结果"};
const collections: Record<string,string> = {messages:"会话消息",events:"会话事件",sessions:"会话",routines:"自动化任务",runs:"运行记录",computers:"计算机",skills:"技能",resources:"资源",resourceTemplates:"资源模板",tools:"工具",bots:"机器人",contents:"资源内容",results:"结果"};

export function toolFields(raw: string): Fields {
  try { return object(JSON.parse(raw)); } catch { return {}; }
}

function FieldList({data}: {data:Fields}) {
  return <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">{Object.entries(data).map(([key,value]) => {
    const text = scalar(value);
    return fields[key] && text ? <div key={key} className="contents"><dt className="text-muted-foreground">{fields[key]}</dt><dd className="whitespace-pre-wrap [overflow-wrap:anywhere]">{key === "name" ? builtinToolLabel(text) ?? text : text}</dd></div> : null;
  })}</dl>;
}

export function BuiltinToolDetail({name,args,result,failed}: {name:string;args:Fields;result:string;failed:boolean}) {
  let parsed: unknown;
  try { parsed = JSON.parse(result); } catch { /* Plain text and streaming output are valid. */ }
  const output = object(parsed);
  const groups = Array.isArray(parsed) ? [["results",parsed] as const] : Object.entries(output).filter((entry): entry is [string,unknown[]] => Object.hasOwn(collections,entry[0]) && Array.isArray(entry[1]));
  const files = name === "chat_reply" && Array.isArray(args.attachments) ? args.attachments : [];
  return <div className="max-h-80 space-y-2 overflow-auto rounded-lg border border-border/60 bg-muted/20 p-3">
    {name === "chat_reply" ? <>
      {typeof args.text === "string" && args.text && <blockquote className="w-fit max-w-full whitespace-pre-wrap rounded-2xl bg-muted px-3 py-2 text-sm [overflow-wrap:anywhere]">{args.text}</blockquote>}
      {output.sent === true && !failed && <span className="text-xs text-muted-foreground">已发送</span>}
    </> : <FieldList data={args}/>}
    {Array.isArray(args.options) && <ul className="list-inside list-disc text-xs">{args.options.map((option,index) => <li key={index}>{scalar(object(option).label) || scalar(option)}</li>)}</ul>}
    {files.map((file,i) => <div className="rounded-md border bg-background px-2 py-1 text-xs" key={i}>附件 {i+1} · {scalar(object(file).name) || scalar(object(file).fileId) || "文件"}</div>)}
    {groups.map(([key,items]) => <details open key={key}><summary className="text-xs font-medium">{collections[key]}（{items.length}）</summary><ol className="mt-1 divide-y">{items.slice(0,50).map((item,i) => {
      const row=object(item);const role=scalar(row.role ?? row.type);const title=scalar(row.title ?? row.name ?? row.uri ?? row.uriTemplate ?? row.id);
      return <li key={i} className="py-1.5 text-xs"><span className="font-medium">{roles[role] ?? (title ? builtinToolLabel(title) ?? title : role || scalar(item))}</span>{typeof row.seq === "number" && <small className="ml-2 text-muted-foreground">#{row.seq}</small>}<p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{scalar(row.content ?? row.text ?? row.snippet ?? row.description ?? row.schedule ?? row.status)}</p></li>;
    })}</ol>{items.length>50 && <small>其余 {items.length-50} 项见完整结果</small>}</details>)}
    {Object.keys(args).length > 0 && name !== "chat_reply" && <details><summary className="text-xs text-muted-foreground">完整参数</summary><pre className="whitespace-pre-wrap break-all text-xs">{JSON.stringify(args,null,2)}</pre></details>}
    {!failed && name !== "chat_reply" && <FieldList data={output}/>}
    {result && (failed || parsed === undefined ? <pre className={`whitespace-pre-wrap break-all text-xs ${failed ? "text-destructive" : ""}`}>{result}</pre> : <details><summary className="text-xs text-muted-foreground">完整结果</summary><pre className="whitespace-pre-wrap break-all text-xs">{result}</pre></details>)}
  </div>;
}
