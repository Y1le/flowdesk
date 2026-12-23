import { state } from './client'

export async function downloadLog(path, query, current) {
  const project = state.project?.id
  if (!project || state.project.role !== 'owner') return
  const response = await fetch('/api/projects/' + project + '/' + path + '/export?' + query, { credentials:'same-origin' })
  if (!response.ok || !response.headers.get('Content-Type')?.startsWith('text/csv')) {
    const error = new Error('Export failed')
    error.status = response.status
    throw error
  }
  const blob = await response.blob()
  if (!current() || state.project?.id !== project || state.project.role !== 'owner') return
  const link = document.createElement('a')
  link.download = path + '.csv'
  link.href = URL.createObjectURL(blob)
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 5000)
}
