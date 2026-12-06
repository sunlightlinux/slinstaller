// The unit tier on Sunlight itself, run by the Jenkins Organization Folder
// of sunlightlinux on every branch and pull request of this repository
// that carries this file.
//
// Why this exists next to .github/workflows/tests.yml: every job there
// runs on Ubuntu, and Sunlight is the system slinstaller installs and
// runs on. This is the same gofmt, vet, build and race-detector run on a
// Sunlight build machine, with the distribution's own Go, C library and
// kernel. Coverage, fuzzing, govulncheck and the dry runs stay in
// tests.yml.
//
// The agent needs the `go` and `gcc` packages; the race detector needs
// cgo. A Go older than the toolchain line of go.mod fetches that
// toolchain by itself.
pipeline {
    // Either build machine: the tests touch nothing of the slpkgs trees.
    agent { label 'sunlight || sunlight2' }

    options {
        timestamps()
        timeout(time: 30, unit: 'MINUTES')
        disableConcurrentBuilds()
        buildDiscarder(logRotator(numToKeepStr: '50'))
    }

    stages {
        stage('Toolchain') {
            steps {
                sh 'go version && gcc --version | head -n 1 && uname -r'
            }
        }

        stage('gofmt') {
            steps {
                sh '''
                    unformatted="$(gofmt -l cmd pkg)"
                    if [ -n "$unformatted" ]; then
                        echo "gofmt would change:"
                        echo "$unformatted"
                        exit 1
                    fi
                '''
            }
        }

        stage('go vet') {
            steps {
                sh 'go vet ./...'
            }
        }

        stage('Build') {
            steps {
                sh 'go build ./...'
            }
        }

        stage('Unit tests with the race detector') {
            steps {
                sh 'go test -race -count=1 -timeout 10m ./...'
            }
        }
    }
}
