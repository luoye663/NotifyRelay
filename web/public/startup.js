// 作为独立的 defer 脚本先于入口模块执行，主模块下载失败时仍能恢复。
(() => {
  const entry = document.querySelector(
    'script[type="module"][src^="/assets/"]',
  );
  if (!entry || new URL(entry.src).origin !== location.origin) return;

  // 在路由初始化前清除临时参数，只在本次加载中保留重试状态。
  const page = new URL(location.href);
  const retried = page.searchParams.has("__nr_retry");
  if (retried) {
    page.searchParams.delete("__nr_retry");
    history.replaceState(history.state, "", page);
  }

  const panel = document.getElementById("startup-error");
  const message = panel.querySelector("p");
  const button = panel.querySelector("button");

  // 入口包加载失败时无法使用应用的翻译资源。
  let mode;
  try {
    mode = localStorage.getItem("notifyrelay.language");
  } catch {
    // 存储不可用时跟随浏览器。
  }
  const preferred =
    mode === "zh-CN" || mode === "en"
      ? mode
      : (navigator.languages?.length
          ? navigator.languages
          : [navigator.language]
        ).find((tag) => /^(zh|en)([-_]|$)/i.test(tag));
  const chinese = /^zh/i.test(preferred ?? "");
  if (chinese) {
    document.documentElement.lang = "zh-CN";
    if (!document.querySelector("title[data-custom]")) {
      document.title = "NotifyRelay 控制台";
    }
    message.textContent = "页面资源加载失败，请重新加载。";
    button.textContent = "重新加载";
  }

  async function retry() {
    message.textContent = chinese ? "正在重新加载页面…" : "Reloading page…";
    button.hidden = true;
    try {
      // 只刷新 HTML 仍可能命中脚本地址下缓存的错误响应。读完响应再导航，让浏览器更新缓存。
      const response = await fetch(entry.src, {
        cache: "reload",
        signal: AbortSignal.timeout(5000),
      });
      await response.arrayBuffer();
    } catch {
      // 旧脚本可能已下线，仍需取回新版 HTML 中的入口地址。
    }
    page.searchParams.set("__nr_retry", Date.now().toString());
    location.replace(page.href);
  }

  entry.addEventListener(
    "error",
    () => {
      panel.hidden = false;
      if (retried) button.addEventListener("click", retry, { once: true });
      else void retry();
    },
    { once: true },
  );
})();
