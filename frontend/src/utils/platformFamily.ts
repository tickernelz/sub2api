import families from '@/constants/platformFamily.builtin.json'

const GROUP_PLATFORM_FAMILY: Record<string, readonly string[]> = families

export function schedulingGroupPlatforms(accountPlatform: string): string[] {
  if (!accountPlatform) return []
  const platforms = new Set<string>([accountPlatform])
  for (const [groupPlatform, members] of Object.entries(GROUP_PLATFORM_FAMILY)) {
    if (members.includes(accountPlatform)) platforms.add(groupPlatform)
  }
  return [...platforms]
}
