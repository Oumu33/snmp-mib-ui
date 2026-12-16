import { useEffect, useState } from 'react';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';

type Profile = { name: string; base_url: string; model: string; protocol: string; key?: string; key_set?: boolean };

async function api(path: string, init?: RequestInit) {
  const r = await fetch(path, { headers: { 'Content-Type': 'application/json' }, ...init });
  return r.json();
}

export default function AIModelCard({ isAdmin }: { isAdmin: boolean }) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [active, setActive] = useState(0);
  const [msg, setMsg] = useState<string | null>(null);
  useEffect(() => {
    api('/api/settings/ai-profiles').then((r) => {
      setProfiles(r.data.profiles?.length ? r.data.profiles : [{ name: 'anyrouter', base_url: '', model: '', protocol: 'anthropic' }]);
      setActive(r.data.active ?? 0);
    }).catch(() => {});
  }, []);
  const upd = (i: number, k: keyof Profile, v: string) =>
    setProfiles((ps) => ps.map((p, j) => (j === i ? { ...p, [k]: v } : p)));
  const save = async () => {
    const r = await api('/api/settings/ai-profiles', { method: 'PUT', body: JSON.stringify({ active, profiles }) });
    setMsg(r.data ? 'AI 模型配置已保存' : '保存失败');
  };
  return (
    <Card className="mb-3">
      <CardHeader className="pb-2"><CardTitle className="text-base">AI 模型</CardTitle></CardHeader>
      <CardContent className="space-y-2">
        {profiles.map((p, i) => (
          <div key={i} className="flex flex-wrap items-center gap-2">
            <label className="flex items-center gap-1 text-sm">
              <input type="radio" checked={active === i} onChange={() => setActive(i)} disabled={!isAdmin} /> 启用
            </label>
            <input className="h-9 w-32 rounded-md border px-2 text-sm" placeholder="名称" value={p.name} onChange={(e) => upd(i, 'name', e.target.value)} disabled={!isAdmin} />
            <input className="h-9 w-64 rounded-md border px-2 text-sm" placeholder="base_url" value={p.base_url} onChange={(e) => upd(i, 'base_url', e.target.value)} disabled={!isAdmin} />
            <input className="h-9 w-52 rounded-md border px-2 text-sm" placeholder="模型名" value={p.model} onChange={(e) => upd(i, 'model', e.target.value)} disabled={!isAdmin} />
            <select className="h-9 rounded-md border px-2 text-sm" value={p.protocol || 'anthropic'} onChange={(e) => upd(i, 'protocol', e.target.value)} disabled={!isAdmin}>
              <option value="anthropic">Anthropic协议</option>
              <option value="openai">OpenAI协议(DeepSeek)</option>
            </select>
            <input type="password" className="h-9 w-52 rounded-md border px-2 text-sm" placeholder={p.key_set ? 'key 已设置（留空不改）' : 'API key'} value={p.key ?? ''} onChange={(e) => upd(i, 'key', e.target.value)} disabled={!isAdmin} />
            <Button variant="ghost" size="sm" disabled={!isAdmin || profiles.length <= 1} onClick={() => setProfiles(profiles.filter((_, j) => j !== i))}>删除</Button>
          </div>
        ))}
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" disabled={!isAdmin} onClick={() => setProfiles([...profiles, { name: '', base_url: '', model: '', protocol: 'openai' }])}>添加一套</Button>
          <Button size="sm" onClick={() => void save()} disabled={!isAdmin}>保存模型</Button>
          {msg && <span className="text-muted-foreground text-xs">{msg}</span>}
        </div>
      </CardContent>
    </Card>
  );
}
