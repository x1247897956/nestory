import {t, useI18n} from "../../i18n";
import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { api } from "../../app/api";
import { ItemList, type Item } from "../workspace/Workspace";
export function Search() {
  useI18n();
  const [params, setParams] = useSearchParams();
  const urlQuery = params.get("q") ?? "";
  const [q, setQ] = useState(urlQuery);
  const [archived, setArchived] = useState(false);
  const [offset, setOffset] = useState(0);
  useEffect(() => {
    setQ(urlQuery);
    setOffset(0);
  }, [urlQuery]);
  const r = useQuery({
    queryKey: ["search", q, archived, offset],
    queryFn: () =>
      api<{ items: Item[]; total: number }>(
        "/search?q=" +
          encodeURIComponent(q) +
          "&include_archived=" +
          archived +
          "&offset=" +
          offset +
          "&limit=20",
      ),
  });
  return (
    <section className="global-view">
      <h1>{t("搜索")}</h1>
      <input
        aria-label={t("搜索标题与正文")}
        value={q}
        onChange={(e) => {
          const next = e.target.value;
          setQ(next);
          setOffset(0);
          setParams(next ? { q: next } : {}, { replace: true });
        }}
        placeholder={t("搜索标题与正文")}
      />
      <label>
        <input
          type="checkbox"
          checked={archived}
          onChange={(e) => {
            setArchived(e.target.checked);
            setOffset(0);
          }}
        />
        {t("包含归档")}</label>
      {r.isError && (
        <p role="alert">
          {t("搜索失败")}<button onClick={() => r.refetch()}>{t("重试")}</button>
        </p>
      )}
      <ItemList items={r.data?.items ?? []} />
      <p>{t("{count} 条结果", {count: r.data?.total ?? 0})}</p>
      <button disabled={offset === 0} onClick={() => setOffset((v) => v - 20)}>
        {t("上一页")}</button>
      <button
        disabled={offset + 20 >= (r.data?.total ?? 0)}
        onClick={() => setOffset((v) => v + 20)}
      >
        {t("下一页")}</button>
    </section>
  );
}
