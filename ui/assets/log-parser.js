// 文件路径：/home/yys/gokins/ui/assets/log-parser.js

const LogParser = {
    parse(rawContent) {
        if (!rawContent) return '<div class="text-gray-500 italic">waiting for output...</div>';

        const lines = rawContent.split('\n');
        let html = '';
        
        let tocItems = [];
        let blockCount = 0;

        let currentBlock = null;
        let currentAnsiColor = '';
        
        // ★ 新增：用于临时记忆当前执行的测试函数名
        let lastTestFuncName = ""; 

        const closeBlock = () => {
            if (currentBlock) {
                html += `</div></div>`; 
                currentBlock = null;
            }
        };

        const urlRegex = /(https?:\/\/[^\s<>"'()\[\]{}]+[^\s<>"'()\[\]{},.!?])/g;

        for (let i = 0; i < lines.length; i++) {
            let rawLine = lines[i];
            let line = rawLine.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
            const pureText = rawLine.replace(/\x1B\[\d+(;\d+)*m/g, '').trim();

            // ★ 新增：美化时间戳 (匹配 YYYY-MM-DD HH:mm:ss 或 HH:mm:ss)
            // 在文本转义后，第一时间把时间包裹起来，防止与后续标签冲突
            const timeRegex = /\b(\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}(?:,\d+)?|\d{2}:\d{2}:\d{2})\b/g;
            line = line.replace(timeRegex, '<span class="t-time">$1</span>');

            const funcMatch = pureText.match(/::(test_[a-zA-Z0-9_]+)/);
            if (funcMatch) {
                lastTestFuncName = funcMatch[1]; 
            }

            // ================== 区块拦截与目录锚点注入 ==================
            
            // ★ 修复：闭合 "📜 执行命令" 区块
            if (currentBlock === 'cmd' && pureText.includes('===================')) {
                closeBlock();
                continue; // 这条分隔线本身不需要显示，直接跳过
            }

            if (pureText.includes('=== 📜 执行命令 ===')) {
                closeBlock();
                currentBlock = 'cmd';
                blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '📜 执行脚本', color: '#94a3b8' });
                // 给脚本块一个专属的字体类 t-code-font
                html += `<div class="t-panel t-panel-cmd" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">📜 脚本执行 (Execute Shell)</div>
                            <div class="t-panel-body t-code-font">`;
                continue;
            }

            if (pureText.includes('test session starts')) {
                closeBlock();
                currentBlock = 'session';
                blockCount++;
                let labelName = lastTestFuncName ? `🧪 ${lastTestFuncName} 函数` : `🧪 Pytest会话-${blockCount}`;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: labelName, color: '#c4b5fd' });
                // 👇 注意这里改成了 data-anchor
                html += `<div class="t-panel t-panel-session" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">🧪 测试会话 (Test Session) - ${lastTestFuncName || '未知'}</div>
                            <div class="t-panel-body">`;
                lastTestFuncName = ""; 
                continue;
            }

            if (pureText.startsWith('Traceback (most recent call last):') || pureText.startsWith('--- Logging error ---')) {
                if (currentBlock !== 'error') {
                    closeBlock();
                    currentBlock = 'error';
                    blockCount++;
                    tocItems.push({ id: `t-anchor-${blockCount}`, label: `❌ 异常报错-${blockCount}`, color: '#ff7b72' });
                    // 👇 注意这里改成了 data-anchor
                    html += `<div class="t-panel t-panel-error" data-anchor="t-anchor-${blockCount}">
                                <div class="t-panel-head">❌ 异常/错误栈 (Traceback & Errors)</div>
                                <div class="t-panel-body">`;
                }
            }

            if (pureText.includes('warnings summary')) {
                closeBlock();
                currentBlock = 'warning';
                blockCount++;
                tocItems.push({ id: `t-anchor-${blockCount}`, label: '⚠️ 警告汇总', color: '#e3b341' });
                // 👇 注意这里改成了 data-anchor
                html += `<div class="t-panel t-panel-warning" data-anchor="t-anchor-${blockCount}">
                            <div class="t-panel-head">⚠️ 警告汇总 (Warnings Summary)</div>
                            <div class="t-panel-body">`;
            }

            // 系统级结果框 (直接打断当前区块)
            if (pureText.includes('=== ✅ 执行成功 ===')) {
                closeBlock();
                html += `<div class="t-sys-msg t-success-msg">✅ 构建成功 (SUCCESS)</div>`;
                continue;
            }
            if (pureText.includes('=== ❌')) {
                closeBlock();
                html += `<div class="t-sys-msg t-error-msg">${pureText.replace(/=/g, '').trim()}</div>`;
                continue;
            }
            if (pureText.includes('=== 🛑')) {
                closeBlock();
                html += `<div class="t-sys-msg t-abort-msg">🛑 任务被手动终止 (ABORTED)</div>`;
                continue;
            }
            if (pureText.includes('=== ⚠️')) {
                closeBlock();
                html += `<div class="t-sys-msg t-warn-msg">${pureText.replace(/=/g, '').trim()}</div>`;
                continue;
            }

            // 跳过完全空行（保持紧凑）
            if (!pureText && !line.trim()) {
                html += `<div class="t-line empty-line"></div>`;
                continue;
            }

            // 4. 行级内容格式化 =====================================

            line = line.replace(urlRegex, '<a href="$1" target="_blank" class="terminal-link">$1</a>');

            let openSpans = 0;
            if (currentAnsiColor) {
                line = `<span style="color: ${currentAnsiColor}">` + line;
                openSpans++;
            }

            line = line.replace(/\x1B\[(\d+)(;\d+)*m/g, (match, p1) => {
                const code = parseInt(p1);
                if (code === 0 || code === 39) {
                    currentAnsiColor = '';
                    let closeTags = '</span>'.repeat(openSpans);
                    openSpans = 0;
                    return closeTags;
                }
                
                let color = '';
                if (code === 31 || code === 91) color = '#ff7b72'; 
                else if (code === 32 || code === 92) color = '#3fb950'; 
                else if (code === 33 || code === 93) color = '#d29922'; 
                else if (code === 34 || code === 94) color = '#58a6ff'; 
                else if (code === 35 || code === 95) color = '#bc8cff'; 
                else if (code === 36 || code === 96) color = '#39c5cf'; 
                else if (code === 90) color = '#8b949e'; 

                if (color) {
                    currentAnsiColor = color;
                    openSpans++;
                    return `<span style="color: ${color}">`;
                }
                return ''; 
            });
            line += '</span>'.repeat(openSpans); 

            let lineClass = "t-line";
            
            if (currentBlock === 'error') {
                lineClass += " t-line-error-soft"; 
            } else if (pureText.match(/\[gw\d+\].*PASSED/)) {
                lineClass += " t-line-passed"; 
            } else if (pureText.match(/\[gw\d+\].*FAILED/)) {
                lineClass += " t-line-error";
            } else if (/live log (start|logreport)/.test(pureText)) {
                lineClass += " t-line-highlight"; 
            } else if (pureText.includes('SyntaxWarning:')) {
                lineClass += " t-line-warn";
            }

            html += `<div class="${lineClass}">${line}</div>`;
        }

        closeBlock(); 

        // ★ 优化：替换 <a> 标签为带有 scrollIntoView 的 <span>，完美避开 Vue 路由 hash 干扰，保证绝对能点击跳转
        let resultHtml = '';
        if (tocItems.length > 0) {
            let tocHtml = `<div class="t-toc">
                            <div class="t-toc-title">📑 快捷导航:</div>
                            <div class="t-toc-links">`;
            tocItems.forEach(item => {
                // 👇 精确锁定当前终端框内的锚点进行滚动
                tocHtml += `<span 
                                onclick="const box = this.closest('.terminal-body'); const target = box.querySelector('[data-anchor=\\'${item.id}\\']'); if(target) target.scrollIntoView({behavior: 'smooth', block: 'start'})" 
                                class="t-toc-btn" 
                                style="color:${item.color}; cursor:pointer;"
                            >${item.label}</span>`;
            });
            // 👇 去底部的逻辑也用 closest 优化，兼容性更好
            tocHtml += `<span onclick="this.closest('.terminal-body').scrollTo({top:999999, behavior:'smooth'})" class="t-toc-btn" style="color:#8b949e; cursor:pointer;">⬇️ 去底部</span>`;
            
            tocHtml += `</div></div>`;
            resultHtml += tocHtml;
        }

        resultHtml += html;
        return resultHtml;
    }
};