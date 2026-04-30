// /home/yys/gokins/ui/assets/auth.js

const Auth = {
    getCredentials() {
        return localStorage.getItem('gokins_auth');
    },

    saveCredentials(user, pass) {
        const token = btoa(`${user}:${pass}`);
        localStorage.setItem('gokins_auth', token);
        localStorage.setItem('gokins_user', user);
    },

    logout() {
        localStorage.removeItem('gokins_auth');
        localStorage.removeItem('gokins_user');
        window.location.href = '/login';
    },

    async fetch(url, options = {}) {
        const token = this.getCredentials();
        
        options.headers = {
            ...options.headers,
            'Authorization': `Basic ${token}`,
            'Content-Type': 'application/json'
        };

        const response = await fetch(url, options);

        // 如果后端返回 401，说明凭证失效，清理并跳回登录
        if (response.status === 401) {
            if (window.location.pathname !== '/login') {
                this.logout();
            }
            throw new Error('Unauthorized');
        }

        return response;
    },

    checkAuth() {
        // 如果 localStorage 里没东西，且当前不是登录页，直接强转
        if (!this.getCredentials() && window.location.pathname !== '/login') {
            window.location.href = '/login';
        }
    }
};

// 立即执行检查逻辑
Auth.checkAuth();