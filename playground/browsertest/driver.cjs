// Headless-Chrome proof of the built playground page. Usage:
//   node driver.cjs <url> <width>
// Prints one JSON object {problems:[...], checked:N}; the Go test fails on any
// problem. Every example of every tab is run through the real wasm.
const puppeteer = require("puppeteer-core");

(async () => {
  const [url, width] = [process.argv[2], parseInt(process.argv[3] || "1100", 10)];
  const problems = [];
  let checked = 0;
  const origin = new URL(url).origin;
  const browser = await puppeteer.launch({
    executablePath: process.env.CHROME,
    headless: true,
    args: ["--no-sandbox", "--disable-gpu"],
  });
  try {
    const page = await browser.newPage();
    await page.setViewport({ width, height: 900 });
    page.on("pageerror", (e) => problems.push("pageerror: " + e.message));
    page.on("console", (m) => { if (m.type() === "error") problems.push("console error: " + m.text()); });
    page.on("request", (r) => {
      if (!r.url().startsWith(origin) && !r.url().startsWith("data:")) problems.push("off-origin request: " + r.url());
    });
    await page.goto(url, { waitUntil: "load" });
    await page.waitForFunction(() => document.getElementById("status").classList.contains("ready"), { timeout: 60000 });

    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    const check = (cond, msg) => { checked++; if (!cond) problems.push(msg); };

    const tabs = [
      { tab: "workflow", sel: "wf-example", run: "wf-run", out: "wf-out" },
      { tab: "expression", sel: "ex-example", run: "ex-run", out: "ex-out" },
      { tab: "pktline", sel: "pk-example", run: "pk-encode", out: "pk-out" },
      { tab: "refnames", sel: "rn-example", run: "rn-run", out: "rn-out", noerr: true },
      { tab: "push", sel: "rp-example", run: "rp-run", out: "rp-out" },
    ];
    for (const t of tabs) {
      await page.click("#t-" + t.tab);
      const names = await page.$$eval("#" + t.sel + " option", (o) => o.map((x) => x.value));
      check(names.length >= 3, t.tab + ": too few examples");
      for (const name of names) {
        await page.select("#" + t.sel, name);
        await page.click("#" + t.run);
        const res = await page.$eval("#" + t.out, (e) => ({ err: !!e.querySelector(".err"), text: e.innerText }));
        const bad = /^(Invalid|Refused)/.test(name);
        check(res.text.length > 0, t.tab + "/" + name + ": empty output");
        // An example named Invalid or Refused must show the Go code's refusal, and
        // every other must not.
        if (t.noerr) check(!res.err, t.tab + "/" + name + ": unexpected error box");
        else check(res.err === bad || (t.tab === "pktline" && !bad && !res.err), t.tab + "/" + name + ": error box " + res.err + ", expected " + bad);
        check((await overflow()) <= 0, t.tab + "/" + name + ": page scrolls horizontally at width " + width + " by " + (await overflow()));
      }
    }

    // Spot checks of specific results, so a green page cannot be an empty one.
    await page.click("#t-workflow");
    await page.select("#wf-example", "Matrix and a dependent job");
    await page.click("#wf-run");
    let txt = await page.$eval("#wf-out", (e) => e.innerText);
    check(/test\/0/.test(txt) && /release/.test(txt) && /4 job instances/i.test(txt), "workflow: expected matrix expansion with exclude (3 test + release = 4 instances), got: " + txt.slice(0, 400));
    await page.click("#t-expression");
    await page.select("#ex-example", "format and join");
    await page.click("#ex-run");
    txt = await page.$eval("#ex-out", (e) => e.innerText);
    check(txt.includes("go-vcs/forge/1.26,1.27") || txt.includes("go-vcs/forge@") , "expression: unexpected value " + txt.slice(0, 200));
    await page.click("#t-pktline");
    await page.select("#pk-example", "Refused: reserved length 0003");
    await page.click("#pk-encode");
    txt = await page.$eval("#pk-out", (e) => e.innerText);
    check(/framing refused|0003|reserved/.test(txt), "pktline: reserved length not refused: " + txt.slice(0, 200));
    await page.click("#t-refnames");
    await page.select("#rn-example", "Fine on Linux, one file on a Mac");
    await page.click("#rn-run");
    txt = await page.$eval("#rn-out", (e) => e.innerText);
    check(/same file as/i.test(txt), "refnames: no fold collision reported: " + txt.slice(0, 300));
    await page.click("#t-push");
    await page.select("#rp-example", "Case collision (macOS, Windows)");
    await page.click("#rp-run");
    txt = await page.$eval("#rp-out", (e) => e.innerText);
    check(/refs\/heads\/Fix vs refs\/heads\/fix|refs\/heads\/fix vs refs\/heads\/Fix/.test(txt), "push: no fold collision reported: " + txt.slice(0, 300));
  } finally {
    await browser.close();
  }
  console.log(JSON.stringify({ problems, checked }));
})().catch((e) => { console.log(JSON.stringify({ problems: ["driver: " + e.message], checked: 0 })); });
