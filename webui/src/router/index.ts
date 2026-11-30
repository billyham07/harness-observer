import { createRouter, createWebHistory } from 'vue-router'
import LogsPage from '@/pages/LogsPage.vue'
import OverviewPage from '@/pages/OverviewPage.vue'
import SessionsPage from '@/pages/SessionsPage.vue'

/**
 * Three routes, all served by the same embedded page: the Go handler rewrites
 * /sessions and /logs to / before reaching the file server, so direct links,
 * refreshes and back/forward all land on the real route rather than a 404.
 */
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'overview', component: OverviewPage },
    { path: '/sessions', name: 'sessions', component: SessionsPage },
    { path: '/logs', name: 'logs', component: LogsPage },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})
