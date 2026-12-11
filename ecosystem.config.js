// pm2 start ecosystem.config.js
module.exports = {
	apps: [
		{
			name: "file-linker",
			script: "/usr/local/bin/file-linker",
			args: "run --config /etc/file-linker/config.json",
			interpreter: "none",
			autorestart: true,
			kill_timeout: 30000,
			time: true,
		},
	],
};
