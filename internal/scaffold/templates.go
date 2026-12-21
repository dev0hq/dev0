package scaffold

import (
	"encoding/json"
	"html"
	"strings"
)

func writeReactStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"dependencies": map[string]string{
			"react":     "^19.0.0",
			"react-dom": "^19.0.0",
		},
		"devDependencies": map[string]string{
			"@vitejs/plugin-react": "^4.3.0",
			"vite":                 "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport react from '@vitejs/plugin-react';\n\nexport default defineConfig({\n  plugins: [react()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"root\"></div><script type=\"module\" src=\"/src/main.jsx\"></script></body>\n</html>\n",
		"src/main.jsx":   "import { StrictMode } from 'react';\nimport { createRoot } from 'react-dom/client';\nimport App from './App.jsx';\n\ncreateRoot(document.getElementById('root')).render(\n  <StrictMode><App /></StrictMode>,\n);\n",
		"src/App.jsx":    "export default function App() {\n  return (\n    <main>\n      <h1>" + escaped + "</h1>\n      <p>React + Vite running on dev0.</p>\n    </main>\n  );\n}\n",
	})
}

func writeVueStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"dependencies": map[string]string{
			"vue": "^3.5.0",
		},
		"devDependencies": map[string]string{
			"@vitejs/plugin-vue": "^5.2.0",
			"vite":               "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport vue from '@vitejs/plugin-vue';\n\nexport default defineConfig({\n  plugins: [vue()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"app\"></div><script type=\"module\" src=\"/src/main.js\"></script></body>\n</html>\n",
		"src/main.js":    "import { createApp } from 'vue';\nimport App from './App.vue';\n\ncreateApp(App).mount('#app');\n",
		"src/App.vue":    "<script setup>\nimport { ref } from 'vue';\nconst count = ref(0);\n</script>\n\n<template>\n  <main>\n    <h1>" + escaped + "</h1>\n    <p>Vue + Vite running on dev0.</p>\n    <button type=\"button\" @click=\"count++\">Count: {{ count }}</button>\n  </main>\n</template>\n",
	})
}

func writeSvelteStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"devDependencies": map[string]string{
			"@sveltejs/vite-plugin-svelte": "^5.0.0",
			"svelte":                       "^5.0.0",
			"vite":                         "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport { svelte } from '@sveltejs/vite-plugin-svelte';\n\nexport default defineConfig({\n  plugins: [svelte()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"app\"></div><script type=\"module\" src=\"/src/main.js\"></script></body>\n</html>\n",
		"src/main.js":    "import { mount } from 'svelte';\nimport App from './App.svelte';\n\nmount(App, { target: document.getElementById('app') });\n",
		"src/App.svelte": "<script>\n  let count = $state(0);\n</script>\n\n<main>\n  <h1>" + escaped + "</h1>\n  <p>Svelte 5 + Vite running on dev0.</p>\n  <button type=\"button\" onclick={() => count++}>Count: {count}</button>\n</main>\n",
	})
}

func writeNextJSStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"scripts": map[string]string{
			"dev":   "next dev -H 127.0.0.1 -p 3000",
			"build": "next build",
			"start": "next start -H 127.0.0.1 -p 3000",
		},
		"dependencies": map[string]string{
			"next":      "^15.0.0",
			"react":     "^19.0.0",
			"react-dom": "^19.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":    writeJSONString(pkg),
		"next.config.mjs": "/** @type {import('next').NextConfig} */\nconst nextConfig = {};\nexport default nextConfig;\n",
		"app/layout.jsx":  "export const metadata = { title: '" + escaped + "' };\n\nexport default function RootLayout({ children }) {\n  return (\n    <html lang=\"en\">\n      <body>{children}</body>\n    </html>\n  );\n}\n",
		"app/page.jsx":    "export default function HomePage() {\n  return (\n    <main>\n      <h1>" + escaped + "</h1>\n      <p>Next.js running on dev0.</p>\n    </main>\n  );\n}\n",
	})
}

func writeSymfonyStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	composer := map[string]any{
		"name":        "app/" + strings.ToLower(name),
		"type":        "project",
		"description": "Symfony starter scaffolded by dev0",
		"require": map[string]string{
			"php": ">=8.2",
		},
		"autoload": map[string]any{
			"psr-4": map[string]string{
				"App\\": "src/",
			},
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"composer.json":                     writeJSONString(composer),
		"public/index.php":                  "<?php\n\ndeclare(strict_types=1);\n\nrequire_once dirname(__DIR__) . '/src/Controller/HomeController.php';\n\n$controller = new App\\Controller\\HomeController();\necho $controller->index();\n",
		"src/Controller/HomeController.php": "<?php\n\ndeclare(strict_types=1);\n\nnamespace App\\Controller;\n\nfinal class HomeController\n{\n    public function index(): string\n    {\n        return '<h1>" + escaped + "</h1><p>Symfony starter running on dev0 with PHP ' . PHP_VERSION . '</p>';\n    }\n}\n",
		"config/routes.yaml":                "home:\n  path: /\n  controller: App\\Controller\\HomeController::index\n",
	})
}

func writeExpressStarter(dir, name string) error {
	safeName, _ := json.Marshal(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":   "node --watch server.js",
			"start": "node server.js",
		},
		"dependencies": map[string]string{
			"express": "^4.21.0",
		},
	}
	serverJS := "import express from 'express';\n\n" +
		"const app = express();\n" +
		"const port = Number(process.env.PORT || 3000);\n\n" +
		"app.use(express.json());\n\n" +
		"app.get('/', (_req, res) => {\n" +
		"  res.json({ name: " + string(safeName) + ", status: 'ok' });\n" +
		"});\n\n" +
		"app.listen(port, '127.0.0.1', () => {\n" +
		"  console.log(`Listening on http://127.0.0.1:${port}`);\n" +
		"});\n"
	return writeScaffoldFiles(dir, map[string]string{
		"package.json": writeJSONString(pkg),
		"server.js":    serverJS,
	})
}

func djangoPackageName(name string) string {
	pkg := sanitizeDBName(name, "app")
	if pkg[0] >= '0' && pkg[0] <= '9' {
		pkg = "app_" + pkg
	}
	return pkg
}

func writeDjangoStarter(dir, name string) error {
	pkg := djangoPackageName(name)
	escaped := html.EscapeString(name)
	managePy := "#!/usr/bin/env python\n" +
		"import os\nimport sys\n\n" +
		"def main():\n" +
		"    os.environ.setdefault('DJANGO_SETTINGS_MODULE', '" + pkg + ".settings')\n" +
		"    from django.core.management import execute_from_command_line\n" +
		"    execute_from_command_line(sys.argv)\n\n" +
		"if __name__ == '__main__':\n" +
		"    main()\n"
	settingsPy := "from pathlib import Path\nimport os\n\n" +
		"BASE_DIR = Path(__file__).resolve().parent.parent\n" +
		"SECRET_KEY = os.environ.get('DJANGO_SECRET_KEY', 'dev0-local-insecure-key-change-in-production')\n" +
		"DEBUG = True\n" +
		"ALLOWED_HOSTS = ['127.0.0.1', 'localhost', '.test']\n\n" +
		"INSTALLED_APPS = [\n" +
		"    'django.contrib.contenttypes',\n" +
		"    'django.contrib.staticfiles',\n" +
		"]\n" +
		"MIDDLEWARE = ['django.middleware.common.CommonMiddleware']\n" +
		"ROOT_URLCONF = '" + pkg + ".urls'\n" +
		"WSGI_APPLICATION = '" + pkg + ".wsgi.application'\n" +
		"DATABASES = {'default': {'ENGINE': 'django.db.backends.sqlite3', 'NAME': BASE_DIR / 'db.sqlite3'}}\n" +
		"STATIC_URL = 'static/'\n"
	urlsPy := "from django.http import HttpResponse\nfrom django.urls import path\n\n" +
		"def home(_request):\n" +
		"    return HttpResponse('<h1>" + escaped + "</h1><p>Django running on dev0.</p>')\n\n" +
		"urlpatterns = [path('', home)]\n"
	wsgiPy := "import os\nfrom django.core.wsgi import get_wsgi_application\n\n" +
		"os.environ.setdefault('DJANGO_SETTINGS_MODULE', '" + pkg + ".settings')\n" +
		"application = get_wsgi_application()\n"
	return writeScaffoldFiles(dir, map[string]string{
		"requirements.txt":   "Django>=5.1,<6.0\n",
		"manage.py":          managePy,
		pkg + "/__init__.py": "",
		pkg + "/settings.py": settingsPy,
		pkg + "/urls.py":     urlsPy,
		pkg + "/wsgi.py":     wsgiPy,
	})
}
