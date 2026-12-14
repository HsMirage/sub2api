import { GITHUB_REPO } from './project'

export { GITHUB_REPO }
// Container registry names are lowercase. Release tags carry no v prefix.
export const DOCKER_IMAGE = `ghcr.io/${GITHUB_REPO.toLowerCase()}`
