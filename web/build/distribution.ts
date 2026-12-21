import type { Plugin } from 'vite'

type Module = string | { path: string; export: string }

type Platform = {
  entry: Module
  auth: string
  payments: string
  requiresProviderAuth?: boolean
}

export type DistributionRegistry = {
  platforms: Readonly<Record<string, Platform>>
  auth: Readonly<Record<string, Module>>
  payments: Readonly<Record<string, Module>>
}

export const webRegistry: DistributionRegistry = {
  platforms: {
    web: { entry: 'src/distribution/web.ts', auth: 'nickname', payments: 'disabled' },
    hosted: {
      entry: { path: 'src/distribution/hosted.ts', export: 'hostedEntry' },
      auth: 'hosted',
      payments: 'hosted',
      requiresProviderAuth: true,
    },
  },
  auth: { nickname: 'src/distribution/nickname.ts', hosted: { path: 'src/distribution/hosted.ts', export: 'hostedAuth' } },
  payments: { disabled: 'src/distribution/disabled.ts', hosted: { path: 'src/distribution/hosted.ts', export: 'hostedPayments' } },
}

function entry<T>(entries: Readonly<Record<string, T>>, name: string, key: string): T {
  if (!Object.hasOwn(entries, name)) throw new Error(`Unsupported ${key}: ${JSON.stringify(name)}`)
  return entries[name]!
}

export function selectDistribution(env: Record<string, string | undefined>, registry = webRegistry) {
  const target = env.BOMBERS_PLATFORM ?? 'web'
  const platform = entry(registry.platforms, target, 'BOMBERS_PLATFORM')
  const authProvider = env.BOMBERS_AUTH_PROVIDER ?? platform.auth
  const paymentsProvider = env.BOMBERS_PAYMENTS_PROVIDER ?? platform.payments
  if (platform.requiresProviderAuth && authProvider === 'nickname') {
    throw new Error(`BOMBERS_PLATFORM ${target} requires provider login`)
  }
  const auth = entry(registry.auth, authProvider, 'BOMBERS_AUTH_PROVIDER')
  const payments = entry(registry.payments, paymentsProvider, 'BOMBERS_PAYMENTS_PROVIDER')
  if (authProvider === 'nickname' && paymentsProvider !== 'disabled') {
    throw new Error(`BOMBERS_PAYMENTS_PROVIDER ${paymentsProvider} requires provider login`)
  }
  return { target, platform: platform.entry, authProvider, auth, paymentsProvider, payments }
}

function moduleImport(name: string, module: Module) {
  return typeof module === 'string'
    ? `import ${name} from ${JSON.stringify('/' + module)}`
    : `import { ${module.export} as ${name} } from ${JSON.stringify('/' + module.path)}`
}

export function distributionPlugin(selected: ReturnType<typeof selectDistribution>): Plugin {
  const id = 'virtual:bombasters-distribution'
  const resolved = '\0' + id
  return {
    name: 'bombasters-distribution',
    resolveId(source) { if (source === id) return resolved },
    load(source) {
      if (source !== resolved) return
      return `
${moduleImport('platform', selected.platform)}
${moduleImport('auth', selected.auth)}
${moduleImport('payments', selected.payments)}
export default {
  target: ${JSON.stringify(selected.target)}, platform,
  authProvider: ${JSON.stringify(selected.authProvider)}, auth,
  paymentsProvider: ${JSON.stringify(selected.paymentsProvider)}, payments,
}
`
    },
  }
}
