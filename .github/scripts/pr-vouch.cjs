// GitHub keeps fork CI behind its own approval setting. This file only handles PR metadata.
const trustLabels = new Map([
  ['collaborator', 'vouch:trusted'],
  ['vouched', 'vouch:trusted'],
  ['bot', 'vouch:unvouched'],
  ['unknown', 'vouch:unvouched'],
  ['denounced', 'vouch:denounced']
])
const overlap = 'possible-duplicate'
const managed = new Set([...trustLabels.values(), overlap])

// A local closing reference is a hint for review, never grounds for closing a PR.
function references(body, repo) {
  const local = (repo.owner + '/' + repo.repo).toLowerCase()
  const closing = /\b(?:fix(?:es|ed)?|clos(?:e|es|ed)|resolv(?:e|es|ed))\s*:?\s+(\S+)/gi
  const ids = []
  for (const [, target] of (body || '').matchAll(closing)) {
    const ref = /^(?:([\w.-]+\/[\w.-]+))?#([1-9]\d*)\b/.exec(target) ||
      /^https:\/\/github\.com\/([\w.-]+\/[\w.-]+)\/issues\/([1-9]\d*)\b/i.exec(target)
    if (ref && (!ref[1] || ref[1].toLowerCase() === local)) ids.push(ref[2])
  }
  return ids
}

module.exports = async function triage({ github, context, status }) {
  const label = trustLabels.get(status)
  if (!label) throw new Error('Unexpected Vouch status')
  const event = context.payload
  const repo = context.repo
  const number = event.pull_request.number
  const pull = { ...repo, pull_number: number }
  const { data: pr } = await github.rest.pulls.get(pull)
  if (pr.state !== 'open' || pr.user.id !== event.pull_request.user.id ||
      !pr.head.repo || pr.head.repo.id === event.repository.id) return

  // Moderation must not depend on label availability or a concurrent label edit.
  if (status === 'denounced') await github.rest.pulls.update({ ...pull, state: 'closed' })
  const desired = [label]
  const refs = new Set(references(pr.body, repo))
  if (status !== 'denounced' && refs.size) {
    const open = await github.paginate(github.rest.pulls.list, {
      ...repo, state: 'open', base: pr.base.ref, per_page: 100
    })
    const matches = open.filter(other => other.number < number &&
      references(other.body, repo).some(ref => refs.has(ref)))
    if (matches.length) {
      desired.push(overlap)
      console.log('Earlier PRs referencing the same issue:', matches.map(p => p.number))
    }
  }

  const issue = { ...repo, issue_number: number }
  const existing = new Set(pr.labels.map(l => l.name))
  for (const name of existing) {
    if (managed.has(name) && !desired.includes(name)) {
      await github.rest.issues.removeLabel({ ...issue, name })
    }
  }
  const labels = desired.filter(name => !existing.has(name))
  if (labels.length) await github.rest.issues.addLabels({ ...issue, labels })
}
