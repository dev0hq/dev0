import DefaultTheme from 'vitepress/theme';
import type { Theme } from 'vitepress';
import './style.css';
import WorkbenchHome from './components/WorkbenchHome.vue';
import ArchitectureDiagram from './components/ArchitectureDiagram.vue';
import UiKitShowcase from './components/UiKitShowcase.vue';

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component('WorkbenchHome', WorkbenchHome);
    app.component('ArchitectureDiagram', ArchitectureDiagram);
    app.component('UiKitShowcase', UiKitShowcase);
  },
} satisfies Theme;
