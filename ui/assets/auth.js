// ui/assets/auth.js

const Auth = {
    // 获取存储的凭证
    getCredentials() {
        return localStorage.getItem('gokins_auth');
    },

    // 保存凭证 (Basic Auth 格式: btoa("user:pass"))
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

    // 封装 fetch
    async fetch(url, options = {}) {
        const token = this.getCredentials();
        
        // 注入 Header
        options.headers = {
            ...options.headers,
            'Authorization': `Basic ${token}`,
            'Content-Type': 'application/json'
        };

        const response = await fetch(url, options);

        // 如果服务端返回 401，跳转登录
        if (response.status === 401) {
            this.logout();
            throw new Error('Unauthorized');
        }

        return response;
    },

    // 检查是否登录，未登录直接跳转
    checkAuth() {
        if (!this.getCredentials() && window.location.pathname !== '/login') {
            window.location.href = '/login';
        }
    }
};

// 页面加载即检查
if (window.location.pathname !== '/login') {
    Auth.checkAuth();
}