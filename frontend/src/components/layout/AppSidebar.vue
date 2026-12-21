<template>
  <!--
    v3「星链」夜空侧栏（Figma「211API · Console v3」C0 / C1 / C13–C15，DESIGN.md · Console）：
    桌面 ≥1280 侧栏固定为简中 184px / 英文 236px，可收成 72px 图标栏。
    平板 768–1279 默认是图标栏，可打开浮层；手机 <768 使用抽屉。
    当前项 = 月白 8% 底 + 左侧 3px 月白竖条（蓝色外发光），不用金色。
  -->
  <aside
    ref="sidebarRef"
    class="sidebar"
    :class="[
      isRail ? 'sidebar--rail' : 'sidebar--full',
      isOverlay ? 'sidebar--overlay' : '',
      { '-translate-x-full': isHidden }
    ]"
    :style="{ display: !supportsInert && isHidden ? 'none' : undefined }"
    :inert="(supportsInert && isHidden) || undefined"
    :aria-hidden="isHidden ? 'true' : undefined"
    :tabindex="isPhone && mobileOpen ? -1 : undefined"
  >
    <!-- Logo / Brand -->
    <div class="sidebar-header" :class="{ 'sidebar-header-collapsed': isRail }">
      <router-link
        :to="homePath"
        class="sidebar-logo transition-opacity hover:opacity-85"
        :class="{ 'sidebar-logo--uploaded': !!siteLogo }"
        :aria-label="siteName"
        @click.capture="handleMenuItemClick(homePath, $event)"
      >
        <img v-if="settingsLoaded" :src="siteLogo || '/logo.svg'" alt="Logo" class="h-full w-full object-contain" />
      </router-link>
      <div v-if="!isRail" class="sidebar-brand">
        <router-link :to="homePath" class="sidebar-brand-title" :title="siteName" @click.capture="handleMenuItemClick(homePath, $event)">
          {{ siteName }}
        </router-link>
        <!-- Version Badge -->
        <VersionBadge :version="siteVersion" />
      </div>
      <button
        v-if="isOverlay"
        type="button"
        class="sidebar-close"
        :aria-label="t('nav.closeMenu')"
        @click="closeMobile"
      >
        <XMarkIcon class="h-5 w-5" />
      </button>
    </div>

    <!-- Navigation -->
    <nav ref="sidebarNavRef" class="sidebar-nav scrollbar-hide">
      <!-- Admin View: Admin menu first, then personal menu -->
      <template v-if="isAdmin">
        <!-- Admin Section -->
        <div class="sidebar-section">
          <template v-for="item in adminNavItems" :key="item.path">
            <!-- Collapsible group (has children) -->
            <template v-if="item.children?.length">
              <button
                type="button"
                class="sidebar-link w-full"
                :class="{
                  'sidebar-link-active': isGroupActive(item) && !isGroupExpanded(item),
                  'sidebar-link-collapsed': isRail
                }"
                :title="item.label"
                :aria-expanded="isRail ? undefined : isGroupExpanded(item)"
                @click="handleGroupClick(item)"
              >
                <component :is="item.icon" class="sidebar-icon" />
                <span v-if="!isRail" class="sidebar-label sidebar-label-flex">
                  <span class="min-w-0 truncate">{{ item.label }}</span>
                  <ChevronDownIcon
                    class="h-4 w-4 flex-shrink-0 transition-transform duration-200"
                    :class="isGroupExpanded(item) ? 'rotate-180' : ''"
                  />
                </span>
              </button>
              <!-- 收起的分组保留在 DOM 中，以 inert 退出键盘和读屏导航 -->
              <div
                v-if="!isRail"
                class="sidebar-children"
                :class="{ 'sidebar-children--collapsed': !isGroupExpanded(item) }"
                :inert="!isGroupExpanded(item) || undefined"
                :aria-hidden="isGroupExpanded(item) ? undefined : 'true'"
              >
                <router-link
                  v-for="child in item.children"
                  :key="child.path"
                  :to="child.path"
                  class="sidebar-link sidebar-link-child"
                  :class="{ 'sidebar-link-active': route.path === child.path }"
                  :title="child.label"
                  @click.capture="handleMenuItemClick(child.path, $event)"
                >
                  <component :is="child.icon" class="h-4 w-4 flex-shrink-0" />
                  <span class="sidebar-label">{{ child.label }}</span>
                </router-link>
              </div>
            </template>
            <!-- Normal item (no children) -->
            <router-link
              v-else
              :to="item.path"
              class="sidebar-link"
              :class="{ 'sidebar-link-active': isActive(item.path), 'sidebar-link-collapsed': isRail }"
              :title="item.label"
              :id="
                item.path === '/admin/accounts'
                  ? 'sidebar-channel-manage'
                  : item.path === '/admin/groups'
                    ? 'sidebar-group-manage'
                    : item.path === '/admin/redeem'
                      ? 'sidebar-wallet'
                      : undefined
              "
              @click.capture="handleMenuItemClick(item.path, $event)"
            >
              <span v-if="item.iconSvg" class="sidebar-icon sidebar-svg-icon" v-html="sanitizeSvg(item.iconSvg)"></span>
              <component v-else :is="item.icon" class="sidebar-icon" />
              <span v-if="!isRail" class="sidebar-label">{{ item.label }}</span>
            </router-link>
          </template>
        </div>

        <!-- Personal Section for Admin (hidden in simple mode) -->
        <div v-if="!authStore.isSimpleMode" class="sidebar-section">
          <div v-if="!isRail" class="sidebar-section-title">
            <span class="sidebar-section-title-text">{{ t('nav.myAccount') }}</span>
          </div>
          <div v-else class="sidebar-rail-divider" aria-hidden="true"></div>

          <router-link
            v-for="item in personalNavItems"
            :key="item.path"
            :to="item.path"
            class="sidebar-link"
            :class="{ 'sidebar-link-active': isActive(item.path), 'sidebar-link-collapsed': isRail }"
            :title="item.label"
            :data-tour="item.path === '/keys' ? 'sidebar-my-keys' : undefined"
            @click.capture="handleMenuItemClick(item.path, $event)"
          >
            <span v-if="item.iconSvg" class="sidebar-icon sidebar-svg-icon" v-html="sanitizeSvg(item.iconSvg)"></span>
            <component v-else :is="item.icon" class="sidebar-icon" />
            <span v-if="!isRail" class="sidebar-label">{{ item.label }}</span>
          </router-link>
        </div>
      </template>

      <!-- Regular User View: grouped as 概览 / 调用 / 账户 / 设置 -->
      <template v-else-if="!appStore.backendModeEnabled">
        <div v-for="(group, gi) in userNavGroups" :key="group.key" class="sidebar-section">
          <div v-if="!isRail" class="sidebar-section-title" :class="{ 'sidebar-section-title--first': gi === 0 }">
            <span class="sidebar-section-title-text">{{ group.label }}</span>
          </div>
          <div v-else-if="gi > 0" class="sidebar-rail-divider" aria-hidden="true"></div>
          <router-link
            v-for="item in group.items"
            :key="item.path"
            :to="item.path"
            class="sidebar-link"
            :class="{ 'sidebar-link-active': isActive(item.path), 'sidebar-link-collapsed': isRail }"
            :title="item.label"
            :data-tour="item.path === '/keys' ? 'sidebar-my-keys' : undefined"
            @click.capture="handleMenuItemClick(item.path, $event)"
          >
            <span v-if="item.iconSvg" class="sidebar-icon sidebar-svg-icon" v-html="sanitizeSvg(item.iconSvg)"></span>
            <component v-else :is="item.icon" class="sidebar-icon" />
            <span v-if="!isRail" class="sidebar-label">{{ item.label }}</span>
          </router-link>
        </div>
      </template>
    </nav>

    <!-- Pixel vignette: 学院一角。背景（月亮、图书馆、松树、地面线）是 CSS 里的 SVG；左侧舞台是随机的像素学子，点击换下一位 -->
    <div v-if="!isRail" class="sidebar-vignette" data-testid="sidebar-vignette">
      <SidebarStudent :active="!isHidden" />
    </div>

    <!-- Bottom: collapse / expand -->
    <div class="sidebar-footer">
      <button
        type="button"
        class="sidebar-link sidebar-link-dim w-full"
        :class="{ 'sidebar-link-collapsed': isRail }"
        :title="isRail ? t('nav.expandSidebar') : undefined"
        :aria-label="isRail ? t('nav.expandSidebar') : t('nav.collapseSidebar')"
        @click="handleCollapseClick"
      >
        <ChevronDoubleLeftIcon v-if="!isRail" class="sidebar-icon" />
        <ChevronDoubleRightIcon v-else class="sidebar-icon" />
        <span v-if="!isRail" class="sidebar-label">{{ t('nav.collapseSidebar') }}</span>
      </button>
    </div>
  </aside>

  <!-- Drawer overlay (phone, and the tablet overlay sidebar) -->
  <transition name="fade">
    <div v-if="isOverlay" class="sidebar-backdrop" @click="closeMobile"></div>
  </transition>
</template>

<script lang="ts">
// Console pages remount the shell on every route change. When the phone drawer is open and the
// old drawer takes the focused control with it, the next drawer picks up focus in the same task.
let drawerFocusHandoff: { key: string | null } | undefined
</script>

<script setup lang="ts">
import { computed, defineAsyncComponent, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAdminSettingsStore, useAppStore, useAuthStore, useOnboardingStore } from '@/stores'
import VersionBadge from '@/components/common/VersionBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeSvg } from '@/utils/sanitize'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, makeSidebarFlag } from '@/utils/featureFlags'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'
import { useBatchImageAccess } from '@/composables/useBatchImageAccess'
import { consoleSidebarWidth, useConsoleViewport } from '@/composables/useConsoleViewport'

// 像素学子（含首页精灵组件和图标）异步加载，不进侧栏首包；未到之前只显示 CSS 背景
const SidebarStudent = defineAsyncComponent(() => import('./SidebarStudent.vue'))

interface NavItem {
  path: string
  label: string
  icon: unknown
  iconSvg?: string
  hideInSimpleMode?: boolean
  children?: NavItem[]
  /**
   * When true, the parent item only toggles the expand/collapse state and
   * does NOT navigate to its `path`. The `path` is purely a stable key.
   */
  expandOnly?: boolean
  /**
   * 可选的功能开关 getter。返回 false 时菜单项被隐藏；返回 undefined/true 时显示。
   * 宽容策略（undefined → 显示）避免 public settings 未加载完成时菜单闪烁消失。
   * Getter 里访问的 reactive 来源（store / composable）会被 computed 自动追踪，
   * 开关切换时菜单自动更新。
   */
  featureFlag?: () => boolean | undefined
  /** 用户菜单分组（Figma：概览 / 调用 / 账户 / 设置）；管理员菜单不分组。 */
  group?: NavGroupKey
}

type NavGroupKey = 'overview' | 'calls' | 'account' | 'settings'
const NAV_GROUP_ORDER: NavGroupKey[] = ['overview', 'calls', 'account', 'settings']

// applyFeatureFlags 递归过滤掉 featureFlag() === false 的节点（含子节点）。
// 使用 `!== false` 宽容语义：undefined（设置未加载）或 true 都视为显示。
function applyFeatureFlags(items: NavItem[]): NavItem[] {
  const out: NavItem[] = []
  for (const item of items) {
    if (item.featureFlag && item.featureFlag() === false) continue
    if (item.children) {
      out.push({ ...item, children: applyFeatureFlags(item.children) })
    } else {
      out.push(item)
    }
  }
  return out
}

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()
const onboardingStore = useOnboardingStore()
const adminSettingsStore = useAdminSettingsStore()
const { canUseBatchImage, refreshBatchImageAccess } = useBatchImageAccess()

const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const mobileOpen = computed(() => appStore.mobileOpen)
const isAdmin = computed(() => authStore.isAdmin)
const sidebarNavRef = ref<HTMLElement | null>(null)
const sidebarRef = ref<HTMLElement | null>(null)
const { isPhone, isTablet, isDesktop } = useConsoleViewport()
const supportsInert = typeof HTMLElement !== 'undefined' && 'inert' in HTMLElement.prototype

// 将桌面侧栏宽度（含收起与展开时的每一帧）同步给 AppLayout
let sidebarResizeObserver: ResizeObserver | null = null
function syncSidebarWidth(width?: number) {
  if (!isDesktop.value) return
  const w = width ?? sidebarRef.value?.getBoundingClientRect().width
  if (w && w > 0) consoleSidebarWidth.value = Math.round(w * 100) / 100
}

// 图标栏：平板默认图标栏（展开时以浮层显示整栏），桌面由用户收起；手机始终是整栏抽屉。
const isOverlay = computed(() => mobileOpen.value && !isDesktop.value)
const isRail = computed(() => (isTablet.value && !mobileOpen.value) || (isDesktop.value && sidebarCollapsed.value))
const isHidden = computed(() => isPhone.value && !mobileOpen.value)

const homePath = computed(() => (isAdmin.value ? '/admin/dashboard' : '/dashboard'))

// Per-group expand/collapse overrides. A group with no entry follows the
// automatic behavior (expanded while the active route is one of its children);
// a chevron click records the user's choice, which wins over the automatic
// state so an active group can still be collapsed manually.
const groupExpandOverrides = ref<Map<string, boolean>>(new Map())

// Site settings from appStore (cached, no flicker)
const siteName = computed(() => appStore.siteName)
const siteLogo = computed(() => sanitizeUrl(appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteVersion = computed(() => appStore.siteVersion)
const settingsLoaded = computed(() => appStore.publicSettingsLoaded)

// SVG Icon Components
const DashboardIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M3.75 6A2.25 2.25 0 016 3.75h2.25A2.25 2.25 0 0110.5 6v2.25a2.25 2.25 0 01-2.25 2.25H6a2.25 2.25 0 01-2.25-2.25V6zM3.75 15.75A2.25 2.25 0 016 13.5h2.25a2.25 2.25 0 012.25 2.25V18a2.25 2.25 0 01-2.25 2.25H6A2.25 2.25 0 013.75 18v-2.25zM13.5 6a2.25 2.25 0 012.25-2.25H18A2.25 2.25 0 0120.25 6v2.25A2.25 2.25 0 0118 10.5h-2.25a2.25 2.25 0 01-2.25-2.25V6zM13.5 15.75a2.25 2.25 0 012.25-2.25H18a2.25 2.25 0 012.25 2.25V18A2.25 2.25 0 0118 20.25h-2.25A2.25 2.25 0 0113.5 18v-2.25z'
        })
      ]
    )
}

const KeyIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M15.75 5.25a3 3 0 013 3m3 0a6 6 0 01-7.029 5.912c-.563-.097-1.159.026-1.563.43L10.5 17.25H8.25v2.25H6v2.25H2.25v-2.818c0-.597.237-1.17.659-1.591l6.499-6.499c.404-.404.527-1 .43-1.563A6 6 0 1121.75 8.25z'
        })
      ]
    )
}

const BatchImageIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M6.827 6.175A2.31 2.31 0 015.186 7.23c-.38.054-.757.112-1.134.175C2.999 7.58 2.25 8.507 2.25 9.574V18a2.25 2.25 0 002.25 2.25h15A2.25 2.25 0 0021.75 18V9.574c0-1.067-.75-1.994-1.802-2.169a47.865 47.865 0 00-1.134-.175 2.31 2.31 0 01-1.64-1.055l-.822-1.316a2.25 2.25 0 00-1.906-1.059H9.554a2.25 2.25 0 00-1.906 1.059l-.821 1.316z'
        }),
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M16.5 12.75a4.5 4.5 0 11-9 0 4.5 4.5 0 019 0zM18.75 10.5h.008v.008h-.008V10.5z'
        })
      ]
    )
}

const ChartIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M3 13.125C3 12.504 3.504 12 4.125 12h2.25c.621 0 1.125.504 1.125 1.125v6.75C7.5 20.496 6.996 21 6.375 21h-2.25A1.125 1.125 0 013 19.875v-6.75zM9.75 8.625c0-.621.504-1.125 1.125-1.125h2.25c.621 0 1.125.504 1.125 1.125v11.25c0 .621-.504 1.125-1.125 1.125h-2.25a1.125 1.125 0 01-1.125-1.125V8.625zM16.5 4.125c0-.621.504-1.125 1.125-1.125h2.25C20.496 3 21 3.504 21 4.125v15.75c0 .621-.504 1.125-1.125 1.125h-2.25a1.125 1.125 0 01-1.125-1.125V4.125z'
        })
      ]
    )
}

const GiftIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M21 11.25v8.25a1.5 1.5 0 01-1.5 1.5H5.25a1.5 1.5 0 01-1.5-1.5v-8.25M12 4.875A2.625 2.625 0 109.375 7.5H12m0-2.625V7.5m0-2.625A2.625 2.625 0 1114.625 7.5H12m0 0V21m-8.625-9.75h18c.621 0 1.125-.504 1.125-1.125v-1.5c0-.621-.504-1.125-1.125-1.125h-18c-.621 0-1.125.504-1.125 1.125v1.5c0 .621.504 1.125 1.125 1.125z'
        })
      ]
    )
}

const UserIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M15.75 6a3.75 3.75 0 11-7.5 0 3.75 3.75 0 017.5 0zM4.501 20.118a7.5 7.5 0 0114.998 0A17.933 17.933 0 0112 21.75c-2.676 0-5.216-.584-7.499-1.632z'
        })
      ]
    )
}

const UsersIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M15 19.128a9.38 9.38 0 002.625.372 9.337 9.337 0 004.121-.952 4.125 4.125 0 00-7.533-2.493M15 19.128v-.003c0-1.113-.285-2.16-.786-3.07M15 19.128v.106A12.318 12.318 0 018.624 21c-2.331 0-4.512-.645-6.374-1.766l-.001-.109a6.375 6.375 0 0111.964-3.07M12 6.375a3.375 3.375 0 11-6.75 0 3.375 3.375 0 016.75 0zm8.25 2.25a2.625 2.625 0 11-5.25 0 2.625 2.625 0 015.25 0z'
        })
      ]
    )
}

const FolderIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M2.25 12.75V12A2.25 2.25 0 014.5 9.75h15A2.25 2.25 0 0121.75 12v.75m-8.69-6.44l-2.12-2.12a1.5 1.5 0 00-1.061-.44H4.5A2.25 2.25 0 002.25 6v12a2.25 2.25 0 002.25 2.25h15A2.25 2.25 0 0021.75 18V9a2.25 2.25 0 00-2.25-2.25h-5.379a1.5 1.5 0 01-1.06-.44z'
        })
      ]
    )
}

const ChannelIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M6.429 9.75L2.25 12l4.179 2.25m0-4.5l5.571 3 5.571-3m-11.142 0L2.25 7.5 12 2.25l9.75 5.25-4.179 2.25m0 0l4.179 2.25L12 17.25 2.25 12m15.321-2.25l4.179 2.25L12 17.25l-9.75-5.25'
        })
      ]
    )
}

const CreditCardIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M2.25 8.25h19.5M2.25 9h19.5m-16.5 5.25h6m-6 2.25h3m-3.75 3h15a2.25 2.25 0 002.25-2.25V6.75A2.25 2.25 0 0019.5 4.5h-15a2.25 2.25 0 00-2.25 2.25v10.5A2.25 2.25 0 004.5 19.5z'
        })
      ]
    )
}

const RechargeSubscriptionIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'currentColor', viewBox: '0 0 1024 1024' },
      [
        h('path', {
          d: 'M512 992C247.3 992 32 776.7 32 512S247.3 32 512 32s480 215.3 480 480c0 84.4-22.2 167.4-64.2 240-8.9 15.3-28.4 20.6-43.7 11.7-15.3-8.8-20.5-28.4-11.7-43.7 36.4-62.9 55.6-134.8 55.6-208 0-229.4-186.6-416-416-416S96 282.6 96 512s186.6 416 416 416c17.7 0 32 14.3 32 32s-14.3 32-32 32z'
        }),
        h('path', {
          d: 'M640 512H384c-17.7 0-32-14.3-32-32s14.3-32 32-32h256c17.7 0 32 14.3 32 32s-14.3 32-32 32zM640 640H384c-17.7 0-32-14.3-32-32s14.3-32 32-32h256c17.7 0 32 14.3 32 32s-14.3 32-32 32z'
        }),
        h('path', {
          d: 'M512 480c-8.2 0-16.4-3.1-22.6-9.4l-128-128c-12.5-12.5-12.5-32.8 0-45.3s32.8-12.5 45.3 0l128 128c12.5 12.5 12.5 32.8 0 45.3-6.3 6.3-14.5 9.4-22.7 9.4z'
        }),
        h('path', {
          d: 'M512 480c-8.2 0-16.4-3.1-22.6-9.4-12.5-12.5-12.5-32.8 0-45.3l128-128c12.5-12.5 32.8-12.5 45.3 0s12.5 32.8 0 45.3l-128 128c-6.3 6.3-14.5 9.4-22.7 9.4z'
        }),
        h('path', {
          d: 'M512 736c-17.7 0-32-14.3-32-32V448c0-17.7 14.3-32 32-32s32 14.3 32 32v256c0 17.7-14.3 32-32 32zM896 992H512c-17.7 0-32-14.3-32-32s14.3-32 32-32h306.8l-73.4-73.4c-12.5-12.5-12.5-32.8 0-45.3s32.8-12.5 45.3 0l128 128c9.2 9.2 11.9 22.9 6.9 34.9S908.9 992 896 992z'
        })
      ]
    )
}

const GlobeIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M12 21a9.004 9.004 0 008.716-6.747M12 21a9.004 9.004 0 01-8.716-6.747M12 21c2.485 0 4.5-4.03 4.5-9S14.485 3 12 3m0 18c-2.485 0-4.5-4.03-4.5-9S9.515 3 12 3m0 0a8.997 8.997 0 017.843 4.582M12 3a8.997 8.997 0 00-7.843 4.582m15.686 0A11.953 11.953 0 0112 10.5c-2.998 0-5.74-1.1-7.843-2.918m15.686 0A8.959 8.959 0 0121 12c0 .778-.099 1.533-.284 2.253m0 0A17.919 17.919 0 0112 16.5c-3.162 0-6.133-.815-8.716-2.247m0 0A9.015 9.015 0 013 12c0-1.605.42-3.113 1.157-4.418'
        })
      ]
    )
}

const ServerIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M5.25 14.25h13.5m-13.5 0a3 3 0 01-3-3m3 3a3 3 0 100 6h13.5a3 3 0 100-6m-16.5-3a3 3 0 013-3h13.5a3 3 0 013 3m-19.5 0a4.5 4.5 0 01.9-2.7L5.737 5.1a3.375 3.375 0 012.7-1.35h7.126c1.062 0 2.062.5 2.7 1.35l2.587 3.45a4.5 4.5 0 01.9 2.7m0 0a3 3 0 01-3 3m0 3h.008v.008h-.008v-.008zm0-6h.008v.008h-.008v-.008zm-3 6h.008v.008h-.008v-.008zm0-6h.008v.008h-.008v-.008z'
        })
      ]
    )
}

const PluginIcon = {
  render: () => h(Icon, { name: 'cube' })
}

const MCPIcon = {
  render: () => h(Icon, { name: 'mcp' })
}

const BellIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M14.857 17.082a23.848 23.848 0 005.454-1.31A8.967 8.967 0 0118 9.75V9a6 6 0 10-12 0v.75a8.967 8.967 0 01-2.312 6.022c1.733.64 3.56 1.085 5.455 1.31m5.714 0a24.255 24.255 0 01-5.714 0m5.714 0a3 3 0 11-5.714 0'
        })
      ]
    )
}

const TicketIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M16.5 6v.75m0 3v.75m0 3v.75m0 3V18m-9-5.25h5.25M7.5 15h3M3.375 5.25c-.621 0-1.125.504-1.125 1.125v3.026a2.999 2.999 0 010 5.198v3.026c0 .621.504 1.125 1.125 1.125h17.25c.621 0 1.125-.504 1.125-1.125v-3.026a2.999 2.999 0 010-5.198V6.375c0-.621-.504-1.125-1.125-1.125H3.375z'
        })
      ]
    )
}

const CogIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M9.594 3.94c.09-.542.56-.94 1.11-.94h2.593c.55 0 1.02.398 1.11.94l.213 1.281c.063.374.313.686.645.87.074.04.147.083.22.127.324.196.72.257 1.075.124l1.217-.456a1.125 1.125 0 011.37.49l1.296 2.247a1.125 1.125 0 01-.26 1.431l-1.003.827c-.293.24-.438.613-.431.992a6.759 6.759 0 010 .255c-.007.378.138.75.43.99l1.005.828c.424.35.534.954.26 1.43l-1.298 2.247a1.125 1.125 0 01-1.369.491l-1.217-.456c-.355-.133-.75-.072-1.076.124a6.57 6.57 0 01-.22.128c-.331.183-.581.495-.644.869l-.213 1.28c-.09.543-.56.941-1.11.941h-2.594c-.55 0-1.02-.398-1.11-.94l-.213-1.281c-.062-.374-.312-.686-.644-.87a6.52 6.52 0 01-.22-.127c-.325-.196-.72-.257-1.076-.124l-1.217.456a1.125 1.125 0 01-1.369-.49l-1.297-2.247a1.125 1.125 0 01.26-1.431l1.004-.827c.292-.24.437-.613.43-.992a6.932 6.932 0 010-.255c.007-.378-.138-.75-.43-.99l-1.004-.828a1.125 1.125 0 01-.26-1.43l1.297-2.247a1.125 1.125 0 011.37-.491l1.216.456c.356.133.751.072 1.076-.124.072-.044.146-.087.22-.128.332-.183.582-.495.644-.869l.214-1.281z'
        }),
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M15 12a3 3 0 11-6 0 3 3 0 016 0z'
        })
      ]
    )
}

const XMarkIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.75' },
      [h('path', { 'stroke-linecap': 'round', 'stroke-linejoin': 'round', d: 'M6 18 18 6M6 6l12 12' })]
    )
}

const ChevronDoubleLeftIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'm18.75 4.5-7.5 7.5 7.5 7.5m-6-15L5.25 12l7.5 7.5'
        })
      ]
    )
}

const OrderIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M9 12h3.75M9 15h3.75M9 18h3.75m3 .75H18a2.25 2.25 0 002.25-2.25V6.108c0-1.135-.845-2.098-1.976-2.192a48.424 48.424 0 00-1.123-.08m-5.801 0c-.065.21-.1.433-.1.664 0 .414.336.75.75.75h4.5a.75.75 0 00.75-.75 2.25 2.25 0 00-.1-.664m-5.8 0A2.251 2.251 0 0113.5 2.25H15a2.25 2.25 0 012.15 1.586m-5.8 0c-.376.023-.75.05-1.124.08C9.095 4.01 8.25 4.973 8.25 6.108V8.25m0 0H4.875c-.621 0-1.125.504-1.125 1.125v11.25c0 .621.504 1.125 1.125 1.125h9.75c.621 0 1.125-.504 1.125-1.125V9.375c0-.621-.504-1.125-1.125-1.125H8.25zM6.75 12h.008v.008H6.75V12zm0 3h.008v.008H6.75V15zm0 3h.008v.008H6.75V18z'
        })
      ]
    )
}

const OrderListIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M19.5 14.25v-2.625a3.375 3.375 0 00-3.375-3.375h-1.5A1.125 1.125 0 0113.5 7.125v-1.5a3.375 3.375 0 00-3.375-3.375H8.25m0 12.75h7.5m-7.5 3H12M10.5 2.25H5.625c-.621 0-1.125.504-1.125 1.125v17.25c0 .621.504 1.125 1.125 1.125h12.75c.621 0 1.125-.504 1.125-1.125V11.25a9 9 0 00-9-9z'
        })
      ]
    )
}

const ChevronDoubleRightIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'm5.25 4.5 7.5 7.5-7.5 7.5m6-15 7.5 7.5-7.5 7.5'
        })
      ]
    )
}

const SignalIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M9.348 14.651a3.75 3.75 0 010-5.303m5.304 0a3.75 3.75 0 010 5.303m-7.425 2.122a6.75 6.75 0 010-9.546m9.546 0a6.75 6.75 0 010 9.546M5.106 18.894c-3.808-3.807-3.808-9.98 0-13.788m13.788 0c3.808 3.807 3.808 9.98 0 13.788M12 12h.008v.008H12V12zm.375 0a.375.375 0 11-.75 0 .375.375 0 01.75 0z'
        })
      ]
    )
}

const ShieldIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M9 12.75L11.25 15 15 9.75m-3-7.036A11.959 11.959 0 013.598 6 11.99 11.99 0 003 9.749c0 5.592 3.824 10.29 9 11.623 5.176-1.332 9-6.03 9-11.622 0-1.31-.21-2.571-.598-3.751h-.152c-3.196 0-6.1-1.248-8.25-3.285z'
        })
      ]
    )
}

const PriceTagIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M9.568 3H5.25A2.25 2.25 0 003 5.25v4.318c0 .597.237 1.17.659 1.591l9.581 9.581c.699.699 1.78.872 2.607.33a18.095 18.095 0 005.223-5.223c.542-.827.369-1.908-.33-2.607L11.16 3.66A2.25 2.25 0 009.568 3z'
        }),
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'M6 6h.008v.008H6V6z'
        })
      ]
    )
}

const ChevronDownIcon = {
  render: () =>
    h(
      'svg',
      { fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': '1.5' },
      [
        h('path', {
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
          d: 'm19.5 8.25-7.5 7.5-7.5-7.5'
        })
      ]
    )
}

// Public-settings flags go through the registry in utils/featureFlags.ts,
// which handles the opt-in vs opt-out fallback when settings haven't loaded
// yet. Admin-only flags (not in public settings) stay inline below.
const flagChannelMonitor = makeSidebarFlag(FeatureFlags.channelMonitor)
const flagPayment = makeSidebarFlag(FeatureFlags.payment)
const flagAvailableChannels = makeSidebarFlag(FeatureFlags.availableChannels)
const flagSubscription = makeSidebarFlag(FeatureFlags.subscription)
const flagCheckout = () => flagPayment() || flagSubscription()

// 购买入口文案随站点计费模式切换：仅充值 → 「充值」，仅订阅 → 「订阅」，否则「充值/订阅」。
const purchaseNavLabel = computed(() => {
  switch (resolveSiteBillingMode(appStore.cachedPublicSettings)) {
    case 'recharge_only':
      return t('nav.recharge')
    case 'subscription_only':
      return t('nav.subscribe')
    default:
      return t('nav.buySubscription')
  }
})
const flagAffiliate = makeSidebarFlag(FeatureFlags.affiliate)
const flagRiskControl = makeSidebarFlag(FeatureFlags.riskControl)
const flagPluginManagement = makeSidebarFlag(FeatureFlags.pluginManagement)
const flagMCP = makeSidebarFlag(FeatureFlags.mcp)
const flagOpsMonitoring = () => adminSettingsStore.opsMonitoringEnabled
const flagAdminPayment = () => adminSettingsStore.paymentEnabled || flagSubscription()
const flagBatchImageAccess = () => canUseBatchImage.value

// 简易模式不显示管理员的个人区，两种布局仍使用相同的渠道入口和开关。
function channelNavItems(): NavItem[] {
  return [
    { path: '/available-channels', label: t('nav.availableChannels'), icon: ChannelIcon, featureFlag: flagAvailableChannels, group: 'calls' },
    { path: '/monitor', label: t('nav.channelStatus'), icon: SignalIcon, featureFlag: flagChannelMonitor, group: 'calls' },
  ]
}

// buildSelfNavItems 构造用户自己的导航项（用户端主菜单和管理员的"我的账户"子菜单共享这组声明）。
// withDashboard=true 时包含仪表盘（用户端），false 时不含（管理员的个人区已经有独立仪表盘入口）。
//
// 条目顺序：密钥 → 用量 → 可用渠道 → 渠道状态 → 订阅/支付 → 兑换/资料。
// 可用渠道紧挨渠道状态之上，让用户"先看自己能用什么、再看对应状态"。
function buildSelfNavItems(withDashboard: boolean): NavItem[] {
  const items: NavItem[] = []
  if (withDashboard) {
    items.push({ path: '/dashboard', label: t('nav.dashboard'), icon: DashboardIcon, group: 'overview' })
  }
  items.push(
    { path: '/keys', label: t('nav.apiKeys'), icon: KeyIcon, group: 'calls' },
    { path: '/batch-image', label: t('nav.batchImage'), icon: BatchImageIcon, hideInSimpleMode: true, featureFlag: flagBatchImageAccess, group: 'calls' },
    { path: '/usage', label: t('nav.usage'), icon: ChartIcon, hideInSimpleMode: true, group: 'calls' },
    ...channelNavItems(),
    { path: '/purchase', label: purchaseNavLabel.value, icon: RechargeSubscriptionIcon, hideInSimpleMode: true, featureFlag: flagCheckout, group: 'account' },
    { path: '/subscriptions', label: t('nav.mySubscriptions'), icon: CreditCardIcon, hideInSimpleMode: true, featureFlag: flagSubscription, group: 'account' },
    { path: '/orders', label: t('nav.myOrders'), icon: OrderListIcon, hideInSimpleMode: true, featureFlag: flagCheckout, group: 'account' },
    { path: '/redeem', label: t('nav.redeem'), icon: GiftIcon, hideInSimpleMode: true, group: 'account' },
    { path: '/affiliate', label: t('nav.affiliate'), icon: UsersIcon, hideInSimpleMode: true, featureFlag: flagAffiliate, group: 'account' },
    { path: '/profile', label: t('nav.profile'), icon: UserIcon, group: 'settings' },
    { path: '/settings/mcp', label: t('mcp.title'), icon: MCPIcon, featureFlag: flagMCP, group: 'settings' },
    ...customMenuItemsForUser.value.map((item): NavItem => ({
      path: `/custom/${item.id}`,
      label: item.label,
      icon: null,
      iconSvg: item.icon_svg,
      group: 'settings',
    })),
  )
  return items
}

// finalizeNav 合并三重过滤：featureFlag 过滤 + simple 模式过滤。
function finalizeNav(items: NavItem[]): NavItem[] {
  const visible = applyFeatureFlags(items)
  return authStore.isSimpleMode ? visible.filter(item => !item.hideInSimpleMode) : visible
}

// User navigation items (for regular users)
const userNavItems = computed((): NavItem[] => finalizeNav(buildSelfNavItems(true)))

const NAV_GROUP_LABEL_KEYS: Record<NavGroupKey, string> = {
  overview: 'nav.groupOverview',
  calls: 'nav.groupCalls',
  account: 'nav.groupAccount',
  settings: 'nav.groupSettings'
}

// 用户菜单按 概览 / 调用 / 账户 / 设置 分组；空组（功能全部关闭或简易模式）不渲染标题。
const userNavGroups = computed(() =>
  NAV_GROUP_ORDER.map((key) => ({
    key,
    label: t(NAV_GROUP_LABEL_KEYS[key]),
    items: userNavItems.value.filter((item) => (item.group ?? 'settings') === key)
  })).filter((group) => group.items.length > 0)
)

// Personal navigation items (for admin's "My Account" section, without Dashboard).
// In simple mode the channel links move into the single admin menu.
const personalNavItems = computed((): NavItem[] => finalizeNav(buildSelfNavItems(false)))

// Custom menu items filtered by visibility
const customMenuItemsForUser = computed(() => {
  const items = appStore.cachedPublicSettings?.custom_menu_items ?? []
  return items
    .filter((item) => item.visibility === 'user')
    .sort((a, b) => a.sort_order - b.sort_order)
})

const customMenuItemsForAdmin = computed(() => {
  return adminSettingsStore.customMenuItems
    .filter((item) => item.visibility === 'admin')
    .sort((a, b) => a.sort_order - b.sort_order)
})

// Admin navigation items
const adminNavItems = computed((): NavItem[] => {
  const monitor: NavItem = {
    path: '/admin/channels/monitor', label: t('nav.channelMonitor'), icon: SignalIcon, featureFlag: flagChannelMonitor
  }
  const baseItems: NavItem[] = [
    { path: '/admin/dashboard', label: t('nav.dashboard'), icon: DashboardIcon },
    { path: '/admin/ops', label: t('nav.ops'), icon: ChartIcon, featureFlag: flagOpsMonitoring },
    { path: '/admin/users', label: t('nav.users'), icon: UsersIcon, hideInSimpleMode: true },
    { path: '/admin/groups', label: t('nav.groups'), icon: FolderIcon },
    {
      path: '/admin/channels',
      label: t('nav.channelManagement'),
      icon: ChannelIcon,
      hideInSimpleMode: true,
      expandOnly: true,
      children: [
        { path: '/admin/channels/pricing', label: t('nav.channelPricing'), icon: PriceTagIcon },
        monitor,
      ],
    },
    // 「仅充值」站点连管理端的「订阅管理」入口也一并收起（路由本身不拦截）。
    { path: '/admin/subscriptions', label: t('nav.subscriptions'), icon: CreditCardIcon, hideInSimpleMode: true, featureFlag: flagSubscription },
    { path: '/admin/accounts', label: t('nav.accounts'), icon: GlobeIcon },
    { path: '/admin/plugins', label: t('nav.plugins'), icon: PluginIcon, featureFlag: flagPluginManagement },
    { path: '/admin/announcements', label: t('nav.announcements'), icon: BellIcon },
    { path: '/admin/proxies', label: t('nav.proxies'), icon: ServerIcon },
    {
      path: '/admin/security-audit',
      label: t('nav.securityAudit'),
      icon: ShieldIcon,
      expandOnly: true,
      featureFlag: flagRiskControl,
      children: [
        { path: '/admin/risk-control', label: t('nav.contentModeration'), icon: ShieldIcon },
        { path: '/admin/prompt-audit', label: t('nav.promptAudit'), icon: ShieldIcon },
      ],
    },
    { path: '/admin/redeem', label: t('nav.redeemCodes'), icon: TicketIcon, hideInSimpleMode: true },
    { path: '/admin/promo-codes', label: t('nav.promoCodes'), icon: GiftIcon, hideInSimpleMode: true },
    {
      path: '/admin/affiliates',
      label: t('nav.affiliateManagement'),
      icon: UsersIcon,
      hideInSimpleMode: true,
      expandOnly: true,
      featureFlag: flagAffiliate,
      children: [
        { path: '/admin/affiliates/invites', label: t('nav.affiliateInviteRecords'), icon: UsersIcon },
        { path: '/admin/affiliates/rebates', label: t('nav.affiliateRebateRecords'), icon: OrderIcon },
        { path: '/admin/affiliates/transfers', label: t('nav.affiliateTransferRecords'), icon: CreditCardIcon },
      ],
    },
    {
      path: '/admin/orders',
      label: t('nav.orderManagement'),
      icon: OrderIcon,
      hideInSimpleMode: true,
      expandOnly: true,
      featureFlag: flagAdminPayment,
      children: [
        { path: '/admin/orders/dashboard', label: t('nav.paymentDashboard'), icon: ChartIcon },
        { path: '/admin/orders', label: t('nav.orderManagement'), icon: OrderIcon },
        { path: '/admin/orders/plans', label: t('nav.paymentPlans'), icon: CreditCardIcon },
      ],
    },
    { path: '/admin/usage', label: t('nav.usage'), icon: ChartIcon },
    { path: '/admin/audit-logs', label: t('nav.auditLogs'), icon: ShieldIcon, hideInSimpleMode: true }
  ]

  const visible = applyFeatureFlags(baseItems)

  // 简易模式保留监控配置，不展开渠道定价、订阅等完整管理菜单。
  if (authStore.isSimpleMode) {
    const filtered = visible.filter(item => !item.hideInSimpleMode)
    if (flagChannelMonitor()) filtered.push(monitor)
    filtered.push({ path: '/keys', label: t('nav.apiKeys'), icon: KeyIcon })
    filtered.push(...applyFeatureFlags(channelNavItems()))
    if (flagMCP()) filtered.push({ path: '/settings/mcp', label: t('mcp.title'), icon: MCPIcon })
    filtered.push({ path: '/admin/settings', label: t('nav.settings'), icon: CogIcon })
    for (const cm of customMenuItemsForAdmin.value) {
      filtered.push({ path: `/custom/${cm.id}`, label: cm.label, icon: null, iconSvg: cm.icon_svg })
    }
    return filtered
  }

  visible.push({ path: '/admin/settings', label: t('nav.settings'), icon: CogIcon })
  for (const cm of customMenuItemsForAdmin.value) {
    visible.push({ path: `/custom/${cm.id}`, label: cm.label, icon: null, iconSvg: cm.icon_svg })
  }
  return visible
})

function toggleSidebar() {
  appStore.toggleSidebar()
}

// 底部按钮：桌面收起 / 展开图标栏；平板图标栏上「展开」以浮层打开整栏，浮层里「收起」关掉浮层。
function handleCollapseClick() {
  if (isDesktop.value) {
    toggleSidebar()
    return
  }
  appStore.setMobileOpen(!mobileOpen.value)
}

function closeMobile() {
  appStore.setMobileOpen(false)
}

function handleMenuItemClick(itemPath: string, event: MouseEvent) {
  if (mobileOpen.value) {
    const navigation = appStore.beginMobileMenuNavigation()
    if (isPhone.value && !event.defaultPrevented && event.button === 0 &&
      !event.metaKey && !event.altKey && !event.ctrlKey && !event.shiftKey) {
      event.preventDefault()
      const source = router.currentRoute.value
      void router.push(itemPath).then(async (failure) => {
        if (isNavigationFailure(failure, NavigationFailureType.cancelled)) return
        // The new header must be mounted even if the old drawer was closed during navigation.
        if (!failure) await nextTick()
        appStore.finishMobileMenuNavigation(navigation, !failure)
      }, () => {
        if (router.currentRoute.value === source) appStore.finishMobileMenuNavigation(navigation)
      })
    } else {
      setTimeout(() => appStore.finishMobileMenuNavigation(navigation), 150)
    }
  }

  // Map paths to tour selectors
  const pathToSelector: Record<string, string> = {
    '/admin/groups': '#sidebar-group-manage',
    '/admin/accounts': '#sidebar-channel-manage',
    '/keys': '[data-tour="sidebar-my-keys"]'
  }

  const selector = pathToSelector[itemPath]
  if (selector && onboardingStore.isCurrentStep(selector)) {
    onboardingStore.nextStep(500)
  }
}

function isActive(path: string): boolean {
  return route.path === path || route.path.startsWith(path + '/')
}

function isGroupActive(item: NavItem): boolean {
  if (!item.children) return false
  return item.children.some(child => route.path === child.path)
}

function isGroupExpanded(item: NavItem): boolean {
  const override = groupExpandOverrides.value.get(item.path)
  if (override !== undefined) return override
  return isGroupActive(item)
}

function toggleGroup(item: NavItem) {
  groupExpandOverrides.value.set(item.path, !isGroupExpanded(item))
}

/**
 * Click handler for collapsible parent items.
 * - When sidebar is collapsed: do nothing (children are not visible).
 * - When `expandOnly` is true: only toggle expand state.
 * - Otherwise (default, e.g. /admin/orders): navigate to the parent path
 *   (router-link semantics) and ensure the group is expanded.
 */
function handleGroupClick(item: NavItem) {
  // 与子菜单渲染同一判断：图标栏里不展开分组；桌面收起后切到平板再打开浮层时 isRail 为 false，应能展开
  if (isRail.value) return
  if (item.expandOnly) {
    toggleGroup(item)
    return
  }
  // Push to path and ensure expanded
  if (route.path !== item.path) {
    if (mobileOpen.value) appStore.beginMobileMenuNavigation()
    router.push(item.path)
  }
  groupExpandOverrides.value.set(item.path, true)
}

// Fetch admin settings (for feature-gated nav items like Ops).
watch(
  isAdmin,
  (v) => {
    if (v) {
      adminSettingsStore.fetch()
    }
  },
  { immediate: true }
)

watch(isDesktop, () => void nextTick(() => syncSidebarWidth()))

watch(mobileOpen, (open) => {
  if (open && isPhone.value) sidebarRef.value?.focus({ preventScroll: true })
}, { flush: 'post' })

const drawerControlSelector = 'a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"])'

function drawerControlKey(control: Element): string {
  return [control.tagName, ...['href', 'title', 'aria-label', 'data-testid'].map((name) => control.getAttribute(name))].join('\n')
}

function drawerControls(drawer: HTMLElement): HTMLElement[] {
  return Array.from(drawer.querySelectorAll<HTMLElement>(drawerControlSelector))
    .filter((control) => control.tabIndex >= 0 && !control.closest('[inert], [aria-hidden="true"]'))
}

function rememberDrawerFocus() {
  const drawer = sidebarRef.value
  if (!drawer || !isPhone.value || !mobileOpen.value) return
  const focused = document.activeElement
  const control = focused instanceof Element && focused !== drawer && drawer.contains(focused)
    ? focused.closest(drawerControlSelector)
    : null
  const handoff = { key: control ? drawerControlKey(control) : null }
  drawerFocusHandoff = handoff
  setTimeout(() => {
    if (drawerFocusHandoff === handoff) drawerFocusHandoff = undefined
  })
}

function adoptDrawerFocus() {
  const handoff = drawerFocusHandoff
  drawerFocusHandoff = undefined
  const drawer = sidebarRef.value
  const focused = document.activeElement
  if (!handoff || !drawer || !isPhone.value || !mobileOpen.value) return
  if (focused && focused !== document.body && focused.isConnected) return
  const controls = drawerControls(drawer)
  const target = controls.find((control) => handoff.key !== null && drawerControlKey(control) === handoff.key) ??
    controls.find((control) => control.classList.contains('sidebar-logo')) ??
    controls[0] ??
    drawer
  target.focus({ preventScroll: true })
}

onMounted(() => {
  if (sidebarRef.value && typeof ResizeObserver !== 'undefined') {
    sidebarResizeObserver = new ResizeObserver((entries) => {
      const box = entries[0]?.borderBoxSize?.[0]
      syncSidebarWidth(box ? box.inlineSize : entries[0]?.contentRect.width)
    })
    sidebarResizeObserver.observe(sidebarRef.value)
  }
  syncSidebarWidth()
  adoptDrawerFocus()
  void refreshBatchImageAccess()
  if (isAdmin.value) {
    adminSettingsStore.fetch()
  }
  // Restore sidebar scroll position after route change re-mounts the component
  if (appStore.sidebarScrollTop > 0 && sidebarNavRef.value) {
    void nextTick(() => {
      if (sidebarNavRef.value) {
        sidebarNavRef.value.scrollTop = appStore.sidebarScrollTop
      }
    })
  }
})

onBeforeUnmount(() => {
  rememberDrawerFocus()
  sidebarResizeObserver?.disconnect()
  sidebarResizeObserver = null
  if (sidebarNavRef.value) {
    appStore.sidebarScrollTop = sidebarNavRef.value.scrollTop
  }
})
</script>

<style scoped>
/*
 * v3 夜空侧栏。数值取自 Figma「211API · Console v3」C0 脚本（L.sidebar / L.rail / L.navItem）：
 * 桌面展开宽度随界面语言固定，导航项使用高 38 的胶囊，分组标题为 12px #7f8ca5。
 * 深色主题只多一条右侧描边，写在 style.css 的全局 .sidebar 里（scoped 的 :global(.dark) 会编译成光秃的 .dark {}）。
 */
.sidebar {
  color: #aab6cb;
  background-color: #091430;
  background-image:
    url('./assets/sidebar-stars.svg'),
    linear-gradient(180deg, #050b18 0%, #091430 55%, #13244b 100%);
  background-repeat: no-repeat;
  background-size: 248px 1800px, 100% 100%;
}

.sidebar--full {
  width: 236px;
}

.sidebar--rail {
  width: 72px;
  background-image:
    url('./assets/rail-stars.svg'),
    linear-gradient(180deg, #050b18 0%, #091430 55%, #13244b 100%);
  background-size: 72px 1800px, 100% 100%;
}

.sidebar--overlay {
  width: min(304px, 86vw);
  box-shadow: 0 18px 40px -14px rgb(0 0 0 / 0.55);
}

/* ---- Brand ---- */
.sidebar-header {
  padding: 22px 24px 20px;
}

.sidebar-header-collapsed {
  justify-content: center;
  gap: 0;
  padding: 18px 0 16px;
}

.sidebar-logo {
  display: block;
  flex: none;
  width: 30px;
  height: 34px;
}

.sidebar-header-collapsed .sidebar-logo {
  width: 32px;
  height: 36px;
}

/* 后台上传的标志多为透明底深色图形，垫白底小圆角（与首页导航一致） */
.sidebar-logo--uploaded,
.sidebar-header-collapsed .sidebar-logo--uploaded {
  width: 34px;
  height: 34px;
  padding: 3px;
  border-radius: 8px;
  background: #fff;
}

.sidebar-brand {
  display: flex;
  min-width: 0;
  flex: 1 1 auto;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}

.sidebar-brand-title {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: #fff;
  font-size: 20px;
  font-weight: 600;
  line-height: 1.2;
  letter-spacing: -0.02em;
}

@media (min-width: 1280px) {
  .sidebar--full:lang(zh) {
    width: 184px;
  }

  .sidebar--full:lang(zh) .sidebar-header {
    column-gap: 6px;
    padding-inline: 16px 6px;
  }

  .sidebar--full:lang(zh) .sidebar-brand {
    gap: 4px;
  }
}

.sidebar-close {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  margin-left: auto;
  border-radius: 999px;
  color: #aab6cb;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.sidebar-close:hover {
  background: rgb(219 230 251 / 0.08);
  color: #fff;
}

/* ---- Nav ---- */
.sidebar-nav {
  padding: 0 16px 12px;
}

.sidebar--rail .sidebar-nav {
  padding: 0 14px 12px;
}

.sidebar-section-title {
  padding: 14px 12px 6px;
  color: #7f8ca5;
  font-size: 12px;
  font-weight: 500;
  letter-spacing: 0.06em;
}

.sidebar-section-title--first {
  padding-top: 0;
}

.sidebar-section-title-text {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar-rail-divider {
  width: 24px;
  height: 1px;
  margin: 8px auto;
  background: #1f2d48;
}

.sidebar-link {
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  height: 38px;
  margin-bottom: 2px;
  padding: 0 12px;
  border-radius: 999px;
  color: #aab6cb;
  font-size: 14px;
  font-weight: 400;
  text-align: left;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.sidebar-link:hover {
  background: rgb(219 230 251 / 0.05);
  color: #e9eef8;
}

.sidebar-link:focus-visible {
  outline: 2px solid rgb(122 162 255 / 0.7);
  outline-offset: 1px;
}

.sidebar-icon {
  display: block;
  flex: none;
  width: 18px;
  height: 18px;
}

/* 当前项：月白 8% 底 + 左侧 3px 月白竖条、蓝色外发光（不用金色） */
.sidebar-link-active,
.sidebar-link-active:hover {
  background: rgb(219 230 251 / 0.08);
  color: #fff;
  font-weight: 500;
}

.sidebar-link-active .sidebar-icon {
  color: #dbe6fb;
}

.sidebar-link-active::before {
  content: '';
  position: absolute;
  top: 10px;
  left: -16px;
  width: 3px;
  height: 18px;
  border-radius: 2px;
  background: #dbe6fb;
  box-shadow: 0 0 8px rgb(122 162 255 / 0.85);
}

.sidebar-link-collapsed {
  justify-content: center;
  gap: 0;
  width: 44px;
  height: 40px;
  margin-left: auto;
  margin-right: auto;
  padding: 0;
}

.sidebar-link-collapsed.sidebar-link-active::before {
  top: 11px;
  left: -14px;
}

.sidebar-link-dim {
  color: #7f8ca5;
}

.sidebar-children {
  margin: 0 0 4px 21px;
  padding-left: 8px;
  border-left: 1px solid #1f2d48;
}

/* 收起的分组不占高度，并由 inert 禁止聚焦 */
.sidebar-children--collapsed {
  height: 0;
  margin-bottom: 0;
  overflow: hidden;
  visibility: hidden;
}

.sidebar-link-child {
  height: 34px;
  gap: 10px;
  font-size: 13px;
}

.sidebar-link-child.sidebar-link-active::before {
  left: -25px;
  top: 8px;
}

.sidebar-label {
  display: block;
  min-width: 0;
  flex: 1 1 auto;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar-label-flex {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

/* ---- Vignette + footer ---- */
.sidebar-vignette {
  position: relative;
  display: block;
  flex: none;
  /* 贴合侧栏宽度，内部用绝对定位保持原像素大小 */
  width: 0;
  min-width: 100%;
  height: 122px;
  overflow: hidden;
  user-select: none;
  /*
   * 背景三层，全是固定像素、不缩放：
   * 1. 月亮 + 光晕：贴右上（中心距右 42px），任何宽度都完整；
   * 2. 图书馆 + 松树（assets/sidebar-scenery.svg，144×106，即原整图 x≥104 的部分）：宽 248 时与原整图同位，
   *    更窄时向左收到 84、再窄从右边裁松树；抽屉 304 时停在 104，地面线向右延展；
   * 3. 地面：2px 线 + 14px 条带，铺满整宽。
   */
  background:
    radial-gradient(circle at calc(100% - 42px) 21px, #f2f5fb 0 8.5px, rgb(241 241 255 / 0.07) 9px 16.5px, transparent 17px),
    url('./assets/sidebar-scenery.svg') no-repeat clamp(84px, calc(100% - 144px), 104px) 0 / 144px 106px,
    linear-gradient(to top, #0b1427 0 14px, #1f2d48 14px 16px, transparent 16px);
}

.sidebar-footer {
  flex: none;
  padding: 6px 16px 14px;
  background: #0b1427;
}

.sidebar--rail .sidebar-footer {
  padding: 6px 14px 14px;
  background: transparent;
}

.sidebar-backdrop {
  position: fixed;
  inset: 0;
  z-index: 30;
  background: rgb(5 11 24 / 0.55);
}

/* Custom SVG icon in sidebar: constrain size without overriding uploaded SVG colors */
.sidebar-svg-icon {
  color: currentColor;
}

.sidebar-svg-icon :deep(svg) {
  display: block;
  width: 1.125rem;
  height: 1.125rem;
}
</style>
