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

// Tells ntfy how a run ended. The topic is the secret, so the whole URL
// (https://ntfy.sh/<topic>) is the Jenkins credential "ntfy-url", a secret
// text. Without the credential, or when the message cannot be sent, the
// log says so and the result of the run stays what it was.
def ntfy(String what, String priority, String tags) {
    try {
        withCredentials([string(credentialsId: 'ntfy-url', variable: 'NTFY_URL')]) {
            withEnv(["NTFY_WHAT=${what}", "NTFY_PRIORITY=${priority}", "NTFY_TAGS=${tags}"]) {
                sh '''
                    curl -fsS -m 15 -o /dev/null \
                        -H "Title: $JOB_NAME #$BUILD_NUMBER $NTFY_WHAT" \
                        -H "Priority: $NTFY_PRIORITY" -H "Tags: $NTFY_TAGS" \
                        -H "Click: $BUILD_URL" \
                        -d "$BUILD_URL" "$NTFY_URL"
                '''
            }
        }
    } catch (err) {
        echo "ntfy: not sent (${err})"
    }
}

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

    // A message when a run fails, and one when the next good run follows it.
    post {
        failure {
            script { ntfy('failed', 'high', 'x') }
        }
        fixed {
            script { ntfy('is fixed', 'default', 'white_check_mark') }
        }
    }
}
