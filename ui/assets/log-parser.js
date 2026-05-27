// 文件路径：/home/yys/gokins/ui/assets/log-parser.js

const LogParser = {
    parse(rawContent) {
        if (!rawContent) return '<div class="text-gray-500 italic">waiting for output...</div>';

        const DAG_PREFIX_RE = /^\[M-?([A-Z0-9]+)\]\s*/;
        const dagLaneColors = {
            'A': '#58a6ff', 'B': '#3fb950', 'C': '#bc8cff',
            'D': '#f59e0b', 'E': '#39c5cf', 'F': '#ff7b72',
        };

        const lines = rawContent.split('\n');
        let html = '';
        let tocItems = [];
        let blockCount = 0;
        let currentBlock = null;
        let currentAnsiColor = '';
        let lastTestFuncName = '';

        let dagBuffer = {};
        let dagLaneAnsiColor = {};
        let dagActive = false;

        const urlRegex = /(https?:\/\/[^\s<>"'()\[\]{}]+[^\s<>"'()\[\]{},.!?])/g;

        // ================== processOneLine（DAG泳道专用，带颜色状态透传）==================
        function processOneLine(rawLine, currentColor = '') {
            let line = rawLine.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
            let openSpans = 0;
            let outColor = currentColor;

            if (currentColor) { line = `<span style="color:${currentColor}">` + line; openSpans++; }

            line = line.replace(/\x1B\[(\d+)(;\d+)*m/g, (match, p1) => {
                const code = parseInt(p1);
                if (code === 0 || code === 39) {
                    outColor = ''; let c = '</span>'.repeat(openSpans); openSpans = 0; return c;
                }
                const colorMap = {
                    31:'#ff7b72', 91:'#ff7b72', 32:'#3fb950', 92:'#3fb950',
                    33:'#d29922', 93:'#d29922', 34:'#58a6ff', 94:'#58a6ff',
                    35:'#bc8cff', 95:'#bc8cff', 36:'#39c5cf', 96:'#39c5cf', 90:'#8b949e'
                };
                const color = colorMap[code];
                if (color) { outColor = color; openSpans++; return `<span style="color:${color}">`; }
                return '';
            });
            line += '</span>'.repeat(openSpans);

            line = line.replace(urlRegex, '<a href="$1" target="_blank" class="terminal-link">$1</a>');

            const customLogMatch = line.match(/^\[(.*?)(?:-|>)第\d+行\s+([\d-:\s,]+)\](.*)/)
                                || line.match(/^\[(.*?-第\d+行)\s+([\d-:\s,]+)\](.*)/);
            if (customLogMatch) {
                line = `<span class="t-log-file">[${customLogMatch[1]}]</span> <span class="t-time">${customLogMatch[2]}</span> ${customLogMatch[3]}`;
            } else {
                const pyLogMatch = line.match(/^(\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}(?:,\d+)?)\s+-\s+([\w\.]+)\s+-\s+([A-Z]+)\s+-\s+(.*)/);
                if (pyLogMatch) {
                    line = `<span class="t-time">${pyLogMatch[1]}</span> <span class="t-log-module">${pyLogMatch[2]}</span> <span class="t-log-level t-lvl-${pyLogMatch[3].toLowerCase()}">${pyLogMatch[3]}</span> <span class="t-log-msg">${pyLogMatch[4]}</span>`;
                } else {
                    line = line.replace(/\b(\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}(?:,\d+)?|\d{2}:\d{2}:\d{2})\b/g, '<span class="t-time">$1</span>');
                }
            }
            return { html: line, color: outColor };
        }

        const closeBlock = () => {
            if (currentBlock) { html += '</div></div>'; currentBlock = null; }
        };

        const flushDagBuffer = () => {
            if (!dagActive) return;
            const lanes = Object.entries(dagBuffer).sort(([a], [b]) => a.localeCompare(b));
            if (lanes.length === 0) { dagActive = false; return; }

            let dagHtml = `<div class="t-dag-grid" style="grid-template-columns: repeat(${lanes.length}, 1fr)">`;
            for (const [laneId, rows] of lanes) {
                // --- 优化这里的颜色获取逻辑 ---
                // 尝试从 ID 获取颜色，如果 ID 是 "01"，尝试取第 1 个颜色
                const colorKeys = Object.keys(dagLaneColors);
                const colorIndex = parseInt(laneId) - 1; // 如果 laneId 是 "01", "02"
                
                let color = dagLaneColors[laneId]; // 先尝试直接匹配 (如 'A')
                if (!color && !isNaN(colorIndex)) {
                    // 如果是数字 ID，按顺序取颜色表里的颜色
                    color = dagLaneColors[colorKeys[colorIndex % colorKeys.length]];
                }
                if (!color) color = '#8b949e'; // 最终兜底灰色
                
                dagHtml += `<div class="t-dag-lane">
                    <div class="t-dag-lane-header" style="border-color:${color};color:${color}">🔀 Worker-${laneId}</div>
                    <div class="t-dag-lane-body">${rows.join('')}</div>
                </div>`;
            }
            dagHtml += '</div>';
            html += dagHtml;

            dagBuffer = {};
            dagLaneAnsiColor = {};
            dagActive = false;
        };

        for (let i = 0; i < lines.length; i++) {
            let rawLine = lines[i];
            const dagMatch = rawLine.match(DAG_PREFIX_RE);

            if (dagMatch) {
                dagActive = true;
                const laneId = dagMatch[1];
                const restRaw = rawLine.slice(dagMatch[0].length);

                if (!dagLaneAnsiColor[laneId]) dagLaneAnsiColor[laneId] = '';
                const { html: processedLine, color: nextColor } = processOneLine(restRaw, dagLaneAnsiColor[laneId]);
                dagLaneAnsiColor[laneId] = nextColor;

                const pureRest = restRaw.replace(/\x1B\[\d+(;\d+)*m/g, '').trim();
                let rowClass = 't-line';
                if (pureRest.match(/\[gw\d+\].*PASSED/)) rowClass += ' t-line-passed';
                else if (pureRest.match(/\[gw\d+\].*FAILED/)) rowClass += ' t-line-error';
                else if (/live log (start|logreport)/.test(pureRest)) rowClass += ' t-line-highlight';
                else if (pureRest.includes('WARNING') || pureRest.includes('WARN')) rowClass += ' t-line-warn';
                else if (pureRest.includes('ERROR')) rowClass += ' t-line-error-soft';

                if (!dagBuffer[laneId]) dagBuffer[laneId] = [];
                dagBuffer[laneId].push(`<div class="${rowClass}">${processedLine}</div>`);
                continue;
            }

            // 非 DAG 行，先 flush
            if (dagActive) flushDagBuffer();

            let line = rawLine.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
            const pureText = rawLine.replace(/\x1B\[\d+(;\d+)*m/g, '').trim();

            const funcMatch = pureText.match(/-k=(test_[a-zA-Z0-9_]+)/)
                           || pureText.match(/::(test_[a-zA-Z0-9_]+)(?:\b|$)/);
            if (funcMatch) lastTestFuncName = funcMatch[1];

            // ================== 1. 区块拦截与目录锚点注入 (Panels) ==================
            if (currentBlock === 'cmd' && pureText.includes('===================')) {
                closeBlock(); continue;
            }
            if (pureText.includes('=== 📜 执行命令 ===')) {
                closeBlock(); currentBlock = 'cmd'; blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '📜 执行脚本', color: '#94a3b8' });
                html += `<div class="t-panel t-panel-cmd" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">📜 脚本执行 (Execute Shell)</div>
                            <div class="t-panel-body t-code-font">`;
                continue;
            }
            if (pureText.includes('test session starts')) {
                closeBlock(); currentBlock = 'session'; blockCount++;
                let labelName = lastTestFuncName ? `🧪 ${lastTestFuncName} 函数` : `🧪 Pytest会话-${blockCount}`;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: labelName, color: '#c4b5fd' });
                html += `<div class="t-panel t-panel-session" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">🧪 测试会话 (Test Session) - ${lastTestFuncName || '未知'}</div>
                            <div class="t-panel-body">`;
                lastTestFuncName = ''; continue;
            }
            if (pureText.includes('short test summary info')) {
                closeBlock(); currentBlock = 'summary'; blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '📊 失败汇总', color: '#ff7b72' });
                html += `<div class="t-panel t-panel-summary" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">📊 失败测试汇总 (Test Summary)</div>
                            <div class="t-panel-body">`;
            }
            if (pureText.includes('⛅️ wrangler')) {
                closeBlock(); currentBlock = 'deploy'; blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '⛅ CF部署', color: '#f59e0b' });
                html += `<div class="t-panel t-panel-deploy" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">⛅️ Cloudflare 部署 (Wrangler)</div>
                            <div class="t-panel-body">`;
            }
            if (pureText.startsWith('Traceback (most recent call last):') || pureText.startsWith('--- Logging error ---')) {
                if (currentBlock !== 'error') {
                    closeBlock(); currentBlock = 'error'; blockCount++;
                    tocItems.push({ id: `t-anchor-${blockCount}`, label: `❌ 异常报错-${blockCount}`, color: '#ff7b72' });
                    html += `<div class="t-panel t-panel-error" data-anchor="t-anchor-${blockCount}">
                                <div class="t-panel-head">❌ 异常/错误栈 (Traceback & Errors)</div>
                                <div class="t-panel-body">`;
                }
            }
            if (pureText.includes('warnings summary')) {
                closeBlock(); currentBlock = 'warning'; blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '⚠️ 警告汇总', color: '#e3b341' });
                html += `<div class="t-panel t-panel-warning" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">⚠️ 警告汇总 (Warnings Summary)</div>
                            <div class="t-panel-body">`;
            }

            if (pureText.includes('✅ 执行成功')) {
                closeBlock(); html += `<div class="t-sys-msg t-success-msg">✅ 构建成功 (SUCCESS)</div>`; continue;
            }
            if (pureText.includes('=== ❌')) {
                closeBlock(); html += `<div class="t-sys-msg t-error-msg">${pureText.replace(/=/g, '').trim()}</div>`; continue;
            }
            if (pureText.includes('🛑 任务被手动中断'))  {
                closeBlock(); html += `<div class="t-sys-msg t-abort-msg">🛑 任务被手动终止 (ABORTED)</div>`; continue;
            }
            if (pureText.includes('=== ⚠️')) {
                closeBlock(); html += `<div class="t-sys-msg t-warn-msg">${pureText.replace(/=/g, '').trim()}</div>`; continue;
            }
            if (!pureText && !line.trim()) { html += `<div class="t-line empty-line"></div>`; continue; }

            // ================== 2. 行级正则与拆解 (Row Modifiers) ==================
            let isIpDivider = false;
            const ipLineMatch = pureText.match(/^={6,}\s*(\d{1,3}(?:\.\d{1,3}){3})\s*={6,}$/);
            if (ipLineMatch) {
                line = `<div class="t-ip-divider">🌐 节点 IP: <span class="t-ip-text">${ipLineMatch[1]}</span></div>`;
                isIpDivider = true;
            }

            if (!isIpDivider) {
                let openSpans = 0;
                if (currentAnsiColor) { line = `<span style="color: ${currentAnsiColor}">` + line; openSpans++; }
                line = line.replace(/\x1B\[(\d+)(;\d+)*m/g, (match, p1) => {
                    const code = parseInt(p1);
                    if (code === 0 || code === 39) {
                        currentAnsiColor = ''; let closeTags = '</span>'.repeat(openSpans); openSpans = 0; return closeTags;
                    }
                    let color = '';
                    if (code === 31 || code === 91) color = '#ff7b72'; else if (code === 32 || code === 92) color = '#3fb950';
                    else if (code === 33 || code === 93) color = '#d29922'; else if (code === 34 || code === 94) color = '#58a6ff';
                    else if (code === 35 || code === 95) color = '#bc8cff'; else if (code === 36 || code === 96) color = '#39c5cf';
                    else if (code === 90) color = '#8b949e';
                    if (color) { currentAnsiColor = color; openSpans++; return `<span style="color: ${color}">`; }
                    return '';
                });
                line += '</span>'.repeat(openSpans);

                line = line.replace(urlRegex, '<a href="$1" target="_blank" class="terminal-link">$1</a>');
                
                // ======= 🌟 新增：对命令执行块中的 $ 变量进行高亮 =======
                if (currentBlock === 'cmd') {
                    // 匹配 $VAR 或 ${VAR} 并包裹一个带颜色样式的 span
                    line = line.replace(/(\$(?:[a-zA-Z_]\w*|\{[a-zA-Z_]\w*\}))/g, '<span style="color: #f59e0b; font-weight: bold;">$1</span>');
                }
                // ===================================================
                const customLogMatch = line.match(/^\[(.*?)(?:-|>)第\d+行\s+([\d-:\s,]+)\](.*)/) || line.match(/^\[(.*?-第\d+行)\s+([\d-:\s,]+)\](.*)/);
                if (customLogMatch) {
                    line = `<span class="t-log-file">[${customLogMatch[1]}]</span> <span class="t-time">${customLogMatch[2]}</span> ${customLogMatch[3]}`;
                } else {
                    const pyLogMatch = line.match(/^(\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}(?:,\d+)?)\s+-\s+([\w\.]+)\s+-\s+([A-Z]+)\s+-\s+(.*)/);
                    if (pyLogMatch) {
                        line = `<span class="t-time">${pyLogMatch[1]}</span> <span class="t-log-module">${pyLogMatch[2]}</span> <span class="t-log-level t-lvl-${pyLogMatch[3].toLowerCase()}">${pyLogMatch[3]}</span> <span class="t-log-msg">${pyLogMatch[4]}</span>`;
                    } else {
                        if (!line.includes('<span class="t-time"')) {
                            line = line.replace(/\b(\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}(?:,\d+)?|\d{2}:\d{2}:\d{2})\b/g, '<span class="t-time">$1</span>');
                        }
                    }
                }

                if (/Uploading\.\.\.\s*\(\d+\/\d+\)/.test(line)) {
                    line = line.replace(/(Uploading\.\.\.\s*\(\d+\/\d+\))/, '<span class="t-uploading">$1 ⏳</span>');
                }
                if (/\|\s+\d+\s+[+-]+(\s*<[^>]+>)*$/.test(line)) {
                    line = line.replace(/(\+*)(-*)((?:<\/\w+>)*)$/, (m, p1, p2, p3) => `<span style="color:#3fb950">${p1}</span><span style="color:#f85149">${p2}</span>${p3}`);
                }
            }

            // ================== 3. 行状态判断 (Line Classes) ==================
            let lineClass = isIpDivider ? 't-line-wrapper' : 't-line';

            if (currentBlock === 'error' || pureText.trim().startsWith('node:internal/modules/')) {
                lineClass += ' t-line-error-soft';
            }
            if (/(HTTPConnectionPool|Unable to connect|Connection refused|No route to host|Max retries exceeded)/i.test(pureText)) {
                lineClass += ' t-line-error-net';
                line = `🔌 <span class="t-net-err-text">${line}</span>`;
            } else if (pureText.match(/\[gw\d+\].*PASSED/)) {
                lineClass += ' t-line-passed';
            } else if (pureText.match(/\[gw\d+\].*FAILED/)) {
                lineClass += ' t-line-error';
            } else if (/live log (start|logreport)/.test(pureText)) {
                lineClass += ' t-line-highlight';
            } else if (pureText.includes('SyntaxWarning:') || pureText.includes('警告:')) {
                lineClass += ' t-line-warn';
            }

            html += `<div class="${lineClass}">${line}</div>`;
        }

        // 循环结束收尾
        flushDagBuffer();
        closeBlock();

        // ================== TOC 生成 ==================
        let resultHtml = '';
        if (tocItems.length > 0) {
            let tocHtml = `<div class="t-toc"><div class="t-toc-title">📑 快捷导航:</div><div class="t-toc-links">`;
            tocItems.forEach(item => {
                tocHtml += `<span onclick="const b=this.closest('.terminal-body'); const t=b.querySelector('[data-anchor=\\'${item.id}\\']'); if(t) t.scrollIntoView({behavior:'smooth', block:'start'})" class="t-toc-btn" style="color:${item.color};">${item.label}</span>`;
            });
            tocHtml += `<span onclick="this.closest('.terminal-body').scrollTo({top:999999, behavior:'smooth'})" class="t-toc-btn" style="color:#8b949e;">⬇️ 去底部</span></div></div>`;
            resultHtml += tocHtml;
        }

        return resultHtml + html;
    }
};