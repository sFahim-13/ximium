#!/bin/sh
# The version for what GitHub builds: the tag, or a number for a trial.
if [ "${GITHUB_REF_TYPE:-}" = tag ]; then echo "${GITHUB_REF_NAME#v}"; else echo "0.0.${GITHUB_RUN_NUMBER:-0}"; fi
