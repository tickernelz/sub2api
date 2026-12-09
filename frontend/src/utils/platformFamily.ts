// Mirrors the backend platform family (service.SchedulingPlatforms): a bucket platform
// queries the platforms listed here, so an account may join every group whose entry
// contains its platform. Keep the two sides in step when a provider becomes schedulable
// from another provider's groups.
const GROUP_PLATFORM_FAMILY: Record<string, readonly string[]> = {
  openai: ['openai', 'experiential']
}

export function schedulingGroupPlatforms(accountPlatform: string): string[] {
  if (!accountPlatform) return []
  const platforms = new Set<string>([accountPlatform])
  for (const [groupPlatform, members] of Object.entries(GROUP_PLATFORM_FAMILY)) {
    if (members.includes(accountPlatform)) platforms.add(groupPlatform)
  }
  return [...platforms]
}
